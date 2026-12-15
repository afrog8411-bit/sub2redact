package guard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestModelInterrupted(t *testing.T) {
	m := fixtureModel(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if spans, err := m.FindContext(ctx, "example"); !errors.Is(err, context.Canceled) || spans != nil {
		t.Fatal("pre-cancelled scan must fail closed")
	}
	t.Run("waiting", func(t *testing.T) {
		// Hold the full budget until after the deadline, then release it. A
		// cancelled request must never obtain scores or require a free permit.
		n := take(t.Context(), cap(cores))
		defer give(n)
		if n != cap(cores) {
			t.Fatal("fixture needs idle model")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		defer cancel()
		result := make(chan error, 1)
		go func() { _, err := m.FindContext(ctx, "example"); result <- err }()
		select {
		case err := <-result:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("wrong deadline status %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("wait outlived context")
		}
	})
	ctx, cancel = context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	spans, err := m.FindContext(ctx, strings.Repeat(" handle the next field ", 300))
	if !errors.Is(err, context.DeadlineExceeded) || spans != nil {
		t.Fatalf("interrupted model returned partial data or unexpected status %v", err)
	}
	if len(cores) != 0 {
		t.Fatal("leaked inference permits")
	}
	if _, err := m.FindContext(t.Context(), "example"); err != nil {
		t.Fatal(err)
	}
}
