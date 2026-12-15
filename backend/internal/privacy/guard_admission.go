package privacy

import (
	"context"
	"time"
)

const (
	guardSlots      = 2
	guardQueueDepth = 2
	guardQueueBody  = 1 << 10
	guardQueueWait  = 80 * time.Millisecond
)

// The scanner visits fields synchronously. Its request owns this budget,
// not the shared detector. Inference time never consumes the queue budget.
type guardBudgetKey struct{}
type guardBudget struct{ remaining time.Duration }

func withGuardBudget(ctx context.Context, bodyBytes int) context.Context {
	// A short model ID may be scanned before a large message. Decide
	// eligibility once for the envelope, independently of field order.
	var budget *guardBudget
	if bodyBytes <= guardQueueBody {
		budget = &guardBudget{remaining: guardQueueWait}
	}
	return context.WithValue(ctx, guardBudgetKey{}, budget)
}

// Only empty permits are shared. Waiters keep their own text on the
// calling goroutine, and cancellation does not leave a queued job behind.
type guardAdmission struct {
	running chan struct{}
	waiting chan struct{}
}

func newGuardAdmission() *guardAdmission {
	return &guardAdmission{
		running: make(chan struct{}, guardSlots),
		waiting: make(chan struct{}, guardQueueDepth),
	}
}

func (a *guardAdmission) acquire(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case a.running <- struct{}{}:
		return true
	default:
	}

	// Large requests and standalone LoadModel calls retain fail-fast admission.
	// Only gateway requests have a budget shared across all their fields.
	budget, _ := ctx.Value(guardBudgetKey{}).(*guardBudget)
	if budget == nil || budget.remaining <= 0 {
		return false
	}
	start := time.Now()
	select {
	case a.waiting <- struct{}{}:
		defer func() { <-a.waiting }()
	default:
		return false
	}

	timer := time.NewTimer(budget.remaining - time.Since(start))
	defer timer.Stop()
	admitted := false
	select {
	case a.running <- struct{}{}:
		admitted = true
	case <-ctx.Done():
	case <-timer.C:
	}
	budget.remaining -= time.Since(start)
	// Cancellation or an expired timer can race with a newly released slot.
	if admitted && (ctx.Err() != nil || budget.remaining <= 0) {
		a.release()
		return false
	}
	return admitted
}

func (a *guardAdmission) release() { <-a.running }
