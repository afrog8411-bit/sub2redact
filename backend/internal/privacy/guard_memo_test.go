package privacy

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGuardMemoScopeAndLifetime(t *testing.T) {
	now := time.Now()
	calls := 0
	detect := guardMemoWithClock(func(context.Context, string) ([]string, error) { calls++; return nil, nil }, func() time.Time { return now })
	text := strings.Repeat("a", 1024)
	scope := []byte("user")
	ctx := withMemoScope(t.Context(), scope)
	scope[0] = 'x'
	check := func(ctx context.Context, s string, want int) {
		t.Helper()
		if values, err := detect(ctx, s); err != nil || len(values) != 0 || calls != want {
			t.Fatalf("values %v err %v calls %d want %d", values, err, calls, want)
		}
	}
	check(ctx, text, 1)
	now = now.Add(guardMemoTTL - time.Nanosecond)
	check(withMemoScope(t.Context(), []byte("user")), text, 1)
	now = now.Add(time.Nanosecond)
	check(ctx, text, 2)
	check(withMemoScope(ctx, nil), text, 3)
	check(t.Context(), text, 4)
	check(withMemoScope(ctx, []byte("user\x00")), text, 5)
	check(ctx, text+"b", 6)
	check(ctx, text[1:], 7)
	check(ctx, text[1:], 8)
	if _, err := detect(ctx, strings.Repeat("a", maxGuardText+1)); err != ErrUnavailable || calls != 8 {
		t.Fatal(err, calls)
	}
}

func TestGuardMemoOnlyCompletedNegatives(t *testing.T) {
	ctx := withMemoScope(t.Context(), []byte("key"))
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	text := strings.Repeat("b", 1024)
	calls := 0
	detect := memoizedGuard(func(context.Context, string) ([]string, error) {
		calls++
		switch calls {
		case 1:
			return nil, ErrBlocked
		case 2:
			return nil, ErrUnavailable
		case 3:
			return []string{"b"}, nil
		case 4:
			cancel()
		}
		return nil, nil
	})
	for i, want := range []error{ErrBlocked, ErrUnavailable, nil, ErrUnavailable, nil, nil, ErrUnavailable} {
		c := ctx
		if i == 3 || i == 6 {
			c = canceled
		}
		values, err := detect(c, text)
		if err != want || (i == 2 && (len(values) != 1 || values[0] != "b")) || calls != min(i+1, 5) {
			t.Fatalf("step %d: %v %v calls %d", i, values, err, calls)
		}
	}
}

func TestGuardMemoBound(t *testing.T) {
	calls := 0
	detect := memoizedGuard(func(context.Context, string) ([]string, error) { calls++; return nil, nil })
	ctx := withMemoScope(t.Context(), []byte("key"))
	prefix := strings.Repeat("c", 1024)
	for range 2 {
		for i := range guardMemoSlots + 1 {
			if _, err := detect(ctx, fmt.Sprint(prefix, i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if calls <= guardMemoSlots+1 {
		t.Fatal("expected eviction")
	}
}

func TestGuardMemoConcurrent(t *testing.T) {
	detect := memoizedGuard(func(context.Context, string) ([]string, error) { return nil, nil })
	ctx := withMemoScope(t.Context(), []byte("key"))
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range 64 {
				if _, err := detect(ctx, strings.Repeat("d", 1024+i)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}
