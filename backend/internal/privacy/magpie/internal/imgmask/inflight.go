package imgmask

import (
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"slices"
	"sync"
)

// Only the lifetime of overlapping calls is shared. The gateway already
// accounts for every caller in both the request and pixel admission budgets.
type flightKey struct{ scope, image [32]byte }
type flight struct {
	done       chan struct{}
	cancel     context.CancelFunc
	users      int
	img        decoded
	lines      []Line
	err        error
	renderOnce sync.Once
	painted    []patch
	format     string
	output     []byte
	paintErr   error
}
type readers struct {
	mu     sync.Mutex
	active map[flightKey]*flight
	read   func(context.Context, *image.RGBA) ([]Line, error)
}

var shared = readers{active: make(map[flightKey]*flight), read: read}

func (r *readers) acquire(key flightKey, raw []byte) *flight {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f := r.active[key]; f != nil {
		f.users++
		return f
	}
	// A disconnected first requester must not cancel another requester's OCR.
	ctx, cancel := context.WithCancel(context.Background())
	f := &flight{done: make(chan struct{}), cancel: cancel, users: 1}
	r.active[key] = f
	go func() {
		defer close(f.done)
		defer cancel()
		defer func() {
			if recover() != nil {
				f.err = errors.New("image reader failed")
			}
		}()
		f.img, f.err = decode(raw)
		if f.err == nil && ctx.Err() == nil {
			f.lines, f.err = r.read(ctx, rgba(f.img.img))
		}
	}()
	return f
}

func (r *readers) release(key flightKey, f *flight) {
	r.mu.Lock()
	f.users--
	last := f.users == 0
	if last {
		delete(r.active, key)
	}
	r.mu.Unlock()
	if last {
		f.cancel()
		// Keep the last gateway permit until the child has actually exited.
		<-f.done
	}
}

// cover clones its image before drawing. Reuse the encoded bytes only when
// both coordinates and labels are identical after request-local scanning.
func (f *flight) paint(img decoded, boxes []patch) (string, []byte, error) {
	f.renderOnce.Do(func() {
		f.painted = slices.Clone(boxes)
		f.format, f.output, f.paintErr = cover(img, boxes)
	})
	if !slices.Equal(f.painted, boxes) {
		return cover(img, boxes)
	}
	return f.format, f.output, f.paintErr
}

func MaskScoped(ctx context.Context, scope []byte, typ string, data []byte, scan func(string) ([]Span, error)) ([]byte, string, error) {
	if len(scope) != 32 {
		return Mask(ctx, typ, data, scan)
	}
	return shared.mask(ctx, flightKey{[32]byte(scope), sha256.Sum256(data)}, typ, data, scan)
}

func (r *readers) mask(ctx context.Context, key flightKey, typ string, raw []byte, scan func(string) ([]Span, error)) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	f := r.acquire(key, raw)
	defer r.release(key, f)
	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case <-f.done:
		if f.err != nil {
			return nil, "", f.err
		}
		return applyWith(ctx, typ, raw, f.img, f.lines, scan, f.paint)
	}
}
