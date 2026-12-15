package privacy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"
)

type memoScopeKey struct{}

func withMemoScope(ctx context.Context, scope []byte) context.Context {
	// Shadow any inherited scope even if this request has no stable identity.
	var key *[sha256.Size]byte
	if len(scope) > 0 {
		sum := sha256.Sum256(scope)
		key = &sum
	}
	return context.WithValue(ctx, memoScopeKey{}, key)
}

const (
	guardMemoSlots = 1024
	guardMemoTTL   = 5 * time.Minute
)

type guardMemoEntry struct {
	digest  [sha256.Size]byte
	expires time.Time
}

func memoizedGuard(next contextDetector) contextDetector {
	return guardMemoWithClock(next, time.Now)
}

func guardMemoWithClock(next contextDetector, now func() time.Time) contextDetector {
	// Each model owns a fixed table of completed negative results. A slot
	// collision can evict an entry, but only the full HMAC can yield a hit.
	var slots [guardMemoSlots]guardMemoEntry
	var mu sync.Mutex
	return func(ctx context.Context, text string) ([]string, error) {
		if ctx.Err() != nil || len(text) > maxGuardText {
			return nil, ErrUnavailable
		}
		scope, _ := ctx.Value(memoScopeKey{}).(*[sha256.Size]byte)
		if scope == nil || len(text) < 1<<10 {
			return next(ctx, text)
		}
		mac := hmac.New(sha256.New, scope[:])
		mac.Write([]byte(text))
		var digest [sha256.Size]byte
		mac.Sum(digest[:0])
		slot := &slots[binary.BigEndian.Uint16(digest[:2])%guardMemoSlots]
		mu.Lock()
		entry := *slot
		mu.Unlock()
		hit := entry.digest == digest && now().Before(entry.expires)
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		if hit {
			return nil, nil
		}
		values, err := next(ctx, text)
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		if err == nil && len(values) == 0 {
			expires := now().Add(guardMemoTTL)
			mu.Lock()
			*slot = guardMemoEntry{digest: digest, expires: expires}
			mu.Unlock()
		}
		return values, err
	}
}
