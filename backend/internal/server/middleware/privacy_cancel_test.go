package middleware

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivacyCanceledScan(t *testing.T) {
	for _, at := range []string{"before", "during", "policy"} {
		t.Run(at, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			scans, forwarded := 0, 0
			engine := privacy.NewEngine(func(string) ([]string, error) { scans++; cancel(); return nil, nil })
			var resolve PolicyResolver
			if at == "policy" {
				resolve = func(context.Context, int64, int64) (string, int64, error) { cancel(); return "enhanced", 1, nil }
			}
			if at == "before" {
				cancel()
			}
			router := gin.New()
			const path = "/v1/chat/completions"
			router.POST(path, PrivacyResponse(), PrivacyWithPolicy(engine, resolve), func(c *gin.Context) { forwarded++; c.Status(200) })
			req := httptest.NewRequestWithContext(ctx, "POST", path, strings.NewReader(`{"model":"demo","messages":[{"role":"user","content":"one"},{"role":"user","content":"two"}]}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			want := 0
			if at == "during" {
				want = 1
			}
			require.Equal(t, 0, forwarded)
			require.Equal(t, want, scans)
			require.Equal(t, 503, w.Code)
		})
	}
}

func TestPrivacyLatePolicy(t *testing.T) {
	router := gin.New()
	const path = "/v1/chat/completions"
	resolve := func(ctx context.Context, _, _ int64) (string, int64, error) { <-ctx.Done(); return "standard", 0, nil }
	router.POST(path, PrivacyResponse(), PrivacyWithPolicy(privacy.NewEngine(nil), resolve), func(*gin.Context) { t.Error("late policy forwarded") })
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"demo","messages":[{"role":"user","content":"one"}]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, 503, w.Code)
}

func TestPrivacyDisconnectDuringScan(t *testing.T) {
	const path = "/v1/chat/completions"
	started, done := make(chan struct{}), make(chan struct{})
	var scans, forwarded atomic.Int32
	router := gin.New()
	router.POST(path, func(c *gin.Context) {
		defer close(done)
		detector := func(string) ([]string, error) {
			if scans.Add(1) == 1 {
				close(started)
				select {
				case <-c.Request.Context().Done():
				case <-time.After(5 * time.Second):
					t.Error("disconnect not observed")
				}
			}
			return nil, nil
		}
		c.Set("fixture-engine", privacy.NewEngine(detector))
		c.Next()
	}, PrivacyResponse(), func(c *gin.Context) { PrivacyWithEngine(c.MustGet("fixture-engine").(*privacy.Engine))(c) }, func(*gin.Context) { forwarded.Add(1) })
	srv := httptest.NewServer(router)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", srv.URL+path, strings.NewReader(`{"model":"fixture","messages":[{"role":"user","content":"one"},{"role":"user","content":"two"}]}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	result := make(chan error, 1)
	go func() {
		res, e := srv.Client().Do(req)
		if res != nil {
			res.Body.Close()
		}
		result <- e
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("server did not finish")
	}
	require.ErrorIs(t, <-result, context.Canceled)
	require.EqualValues(t, 1, scans.Load())
	require.Zero(t, forwarded.Load())
}
