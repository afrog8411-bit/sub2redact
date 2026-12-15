package privacy

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

func TestGuardAdmissionQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newGuardAdmission()
		ctx := context.Background()
		large := withGuardBudget(ctx, guardQueueBody+1)
		for range 2 {
			if !a.acquire(large) {
				t.Fatal("long text refused despite a free slot")
			}
		}
		start := time.Now()
		if a.acquire(large) || a.acquire(ctx) || time.Since(start) != 0 {
			t.Fatal("large field or standalone detector queued")
		}
		wait := func(ctx context.Context) <-chan bool {
			done := make(chan bool, 1)
			go func() { done <- a.acquire(withGuardBudget(ctx, guardQueueBody)) }()
			synctest.Wait()
			return done
		}
		cancelCtx, cancel := context.WithCancel(ctx)
		first, second := wait(cancelCtx), wait(ctx)
		if len(a.waiting) != 2 || a.acquire(withGuardBudget(ctx, 1)) || time.Since(start) != 0 {
			t.Fatal("queue depth exceeded or overflow waited")
		}
		cancel()
		if <-first || len(a.waiting) != 1 || len(a.running) != 2 || time.Since(start) != 0 {
			t.Fatal("cancellation did not promptly free just one waiting place")
		}
		time.Sleep(guardQueueWait / 4)
		a.release()
		if !<-second || len(a.waiting) != 0 || len(a.running) != 2 {
			t.Fatal("a short request could not take the released slot")
		}
		start = time.Now()
		if a.acquire(withGuardBudget(ctx, 1)) || time.Since(start) != guardQueueWait || len(a.waiting) != 0 {
			t.Fatal("timeout did not release the waiting place at the limit")
		}
		a.release()
		a.release()
		if a.acquire(cancelCtx) || len(a.running) != 0 {
			t.Fatal("already cancelled request consumed a free slot")
		}
	})
}

func TestGuardAdmissionRequestBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		a := newGuardAdmission()
		for range guardSlots {
			a.acquire(ctx)
		}
		e := NewEngine(nil)
		calls := 0
		e.detect = func(ctx context.Context, text string) ([]string, error) {
			if text == "m" {
				return nil, nil
			}
			if !a.acquire(ctx) {
				return nil, ErrUnavailable
			}
			calls++
			// Model execution is not queue time. A competing request takes
			// the just-released slot before the next field starts.
			time.Sleep(2 * guardQueueWait)
			a.release()
			if !a.acquire(context.Background()) {
				t.Fatal("could not simulate competing request")
			}
			return []string{text}, nil
		}
		body := []byte(`{"model":"m","messages":[{"role":"system","content":"alpha"},{"role":"user","content":"beta"}]}`)
		start := time.Now()
		time.AfterFunc(3*guardQueueWait/4, a.release)
		x, err := e.PrepareContext(ctx, "chat", body, 1, 1)
		if x != nil || err != ErrUnavailable || calls != 1 || time.Since(start) != 3*guardQueueWait {
			t.Fatalf("second field did not share the wait limit: err=%v calls=%d duration=%v", err, calls, time.Since(start))
		}
		// A new request using the same parent context gets a fresh budget.
		start = time.Now()
		time.AfterFunc(guardQueueWait/2, a.release)
		x, err = e.PrepareContext(ctx, "responses", []byte(`{"model":"m","input":"gamma"}`), 1, 1)
		if err != nil || !x.Active() || calls != 2 || time.Since(start) != 5*guardQueueWait/2 {
			t.Fatalf("new request failed: err=%v calls=%d duration=%v", err, calls, time.Since(start))
		}
		x.Close()
	})
}

func TestGuardAdmissionFailsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		done := make(chan error, guardSlots)
		detect := guardContextDetector(func(_ context.Context, text string) ([]magpie.Span, error) {
			switch text {
			case "m":
				return nil, nil
			case "hold":
				<-hold
			case "blocked":
				return []magpie.Span{{Label: "common_secret", End: len(text)}}, nil
			default:
				return []magpie.Span{{Label: "private_person", End: len(text)}}, nil
			}
			return nil, nil
		})
		ctx := context.Background()
		for range guardSlots {
			go func() { _, err := detect(ctx, "hold"); done <- err }()
		}
		synctest.Wait()
		e := NewEngine(nil)
		e.detect = detect
		const body = `{"model":"m","input":"short"}`
		for _, n := range []int{guardQueueBody + 1, guardQueueBody} {
			start := time.Now()
			x, err := e.PrepareContext(ctx, "responses", []byte(body+strings.Repeat(" ", n-len(body))), 1, 1)
			want := time.Duration(0)
			if n <= guardQueueBody {
				want = guardQueueWait
			}
			if x != nil || err != ErrUnavailable || time.Since(start) != want {
				t.Fatal("overload failed open or waited beyond the limit")
			}
		}
		blocked := make(chan bool, 1)
		go func() {
			values, err := detect(withGuardBudget(ctx, 7), "blocked")
			blocked <- values == nil && err == ErrBlocked
		}()
		synctest.Wait()
		time.AfterFunc(guardQueueWait/2, func() { close(hold) })
		x, err := e.PrepareContext(ctx, "responses", []byte(body), 1, 1)
		if err != nil || !x.Active() || strings.Contains(string(x.Body), "short") ||
			!strings.Contains(x.Restore(string(x.Body)), `"input":"short"`) {
			t.Fatalf("queued request did not mask and restore: %v", err)
		}
		x.Close()
		if !<-blocked {
			t.Fatal("admitting a waiter bypassed the block policy")
		}
		for range guardSlots {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	})
}
