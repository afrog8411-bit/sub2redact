// Package drain coordinates HTTP shutdown with hijacked WebSocket handlers.
package drain

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

func Timeout(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 180 * time.Second, nil
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 1 || seconds > 3600 {
		return 0, errors.New("SUB2REDACT_DRAIN_SECONDS must be an integer between 1 and 3600")
	}
	return time.Duration(seconds) * time.Second, nil
}

type key struct{}

type Gate struct {
	stopping, force context.Context
	begin, abort    context.CancelFunc
	mu              sync.Mutex
	active          int
	empty           chan struct{}
}

func New() *Gate {
	stopping, begin := context.WithCancel(context.Background())
	force, abort := context.WithCancel(context.Background())
	return &Gate{stopping: stopping, begin: begin, force: force, abort: abort, empty: make(chan struct{})}
}

// Signals provides server lifetime signals independent of request cancellation.
func Signals(ctx context.Context) (stopping, force context.Context) {
	if g, ok := ctx.Value(key{}).(*Gate); ok {
		return g.stopping, g.force
	}
	return context.Background(), context.Background()
}

func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		if g.stopping.Err() != nil {
			g.mu.Unlock()
			w.Header().Set("Retry-After", "1")
			http.Error(w, "server restarting", http.StatusServiceUnavailable)
			return
		}
		g.active++
		g.mu.Unlock()
		defer func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.active--
			if g.active == 0 && g.stopping.Err() != nil {
				close(g.empty)
			}
		}()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), key{}, g)))
	})
}

// Begin seals admission before testing for zero active handlers.
func (g *Gate) Begin() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopping.Err() != nil {
		return
	}
	g.begin()
	if g.active == 0 {
		close(g.empty)
	}
}

// Shutdown shares one deadline across ordinary requests and upgraded connections.
func (g *Gate) Shutdown(ctx context.Context, server *http.Server) error {
	g.Begin()
	err := server.Shutdown(ctx)
	if ctx.Err() == nil {
		select {
		case <-g.empty:
			return err
		case <-ctx.Done():
		}
	}
	g.abort()
	_ = server.Close()
	// Allow cancellation-aware handlers to release resources before app cleanup.
	select {
	case <-g.empty:
	case <-time.After(2 * time.Second):
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}
