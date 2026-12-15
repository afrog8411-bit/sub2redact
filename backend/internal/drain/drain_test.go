package drain

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTimeout(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 180 * time.Second, "1": time.Second, "3600": time.Hour} {
		if got, err := Timeout(value); err != nil || got != want {
			t.Errorf("%q: %v %v", value, got, err)
		}
	}
	for _, value := range []string{"0", "-1", "3601", "1.5", "abc", "99999999999999999999999"} {
		if _, err := Timeout(value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
}

func TestDrainSSE(t *testing.T) {
	g := New()
	release := make(chan struct{})
	handler := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-release:
			io.WriteString(w, "data: last\n\n")
		}
	}))
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	g.Begin()
	g.Begin()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 503 {
		t.Fatal(rec.Code)
	}
	done := make(chan error, 1)
	go func() { done <- g.Shutdown(ctx, server.Config) }()
	select {
	case <-g.empty:
		t.Fatal("released active stream")
	default:
	}
	close(release)
	b, err := io.ReadAll(res.Body)
	if err != nil || string(b) != "data: first\n\ndata: last\n\n" {
		t.Fatalf("stream: %q %v", b, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
