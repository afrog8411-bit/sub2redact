package imgmask

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOverlappingRecognition(t *testing.T) {
	var raw bytes.Buffer
	require.NoError(t, png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 360, 80))))
	var calls atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	r := readers{active: make(map[flightKey]*flight), read: func(ctx context.Context, _ *image.RGBA) ([]Line, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		}
		return []Line{{Word{Text: "sample@outlook.com", Box: image.Rect(20, 10, 320, 60)}}}, nil
	}}
	type result struct {
		data []byte
		err  error
	}
	submit := func(ctx context.Context, k byte, tag string) chan result {
		done := make(chan result, 1)
		go func() {
			out, _, err := r.mask(ctx, flightKey{scope: [32]byte{k}}, "image/png", raw.Bytes(), func(text string) ([]Span, error) {
				if tag == "block" {
					return nil, errors.New("blocked")
				}
				if tag == "" {
					return nil, nil
				}
				return []Span{{Start: 0, End: len(text), Tag: tag}}, nil
			})
			done <- result{out, err}
		}()
		return done
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := submit(ctx, 1, "first")
	<-started
	a := submit(t.Context(), 1, "hello")
	b := submit(t.Context(), 1, "hello")
	c := submit(t.Context(), 1, "")
	d := submit(t.Context(), 1, "block")
	other := submit(t.Context(), 2, "other")
	<-started
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		f := r.active[flightKey{scope: [32]byte{1}}]
		return f != nil && f.users == 5
	}, time.Second, time.Millisecond)
	cancel()
	require.ErrorIs(t, (<-first).err, context.Canceled)
	close(release)
	aa, bb, cc, dd, oo := <-a, <-b, <-c, <-d, <-other
	for _, v := range []result{aa, bb, cc, oo} {
		require.NoError(t, v.err)
	}
	require.Equal(t, int32(2), calls.Load())
	require.Equal(t, aa.data, bb.data)
	require.NotEqual(t, aa.data, raw.Bytes())
	require.Equal(t, raw.Bytes(), cc.data)
	require.EqualError(t, dd.err, "blocked")
	require.Nil(t, dd.data)
	require.Empty(t, r.active)
	require.NoError(t, (<-submit(t.Context(), 1, "new")).err)
	require.Equal(t, int32(3), calls.Load(), "no result should survive the last caller")
}

func TestLastWaiterStopsReader(t *testing.T) {
	var raw bytes.Buffer
	require.NoError(t, png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stopped atomic.Bool
	r := readers{active: make(map[flightKey]*flight), read: func(worker context.Context, _ *image.RGBA) ([]Line, error) {
		cancel()
		<-worker.Done()
		stopped.Store(true)
		return nil, worker.Err()
	}}
	_, _, err := r.mask(ctx, flightKey{}, "image/png", raw.Bytes(), nil)
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, stopped.Load())
	require.Empty(t, r.active)
}
