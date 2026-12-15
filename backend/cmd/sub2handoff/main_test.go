package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"

	"sync/atomic"
	"testing"
	"time"
)

func setup(t *testing.T, h http.HandlerFunc) *gate {
	t.Helper()
	backend := httptest.NewServer(h)
	t.Cleanup(backend.Close)
	return newGate(backend.Listener.Addr().String(), 3*time.Second, 1)
}

func check(t *testing.T, g *gate, path string, code int) status {
	t.Helper()
	method := "POST"
	if path == "/status" {
		method = "GET"
	}
	rr := httptest.NewRecorder()
	g.control().ServeHTTP(rr, httptest.NewRequest(method, path, nil))
	var got status
	if rr.Code != code || json.Unmarshal(rr.Body.Bytes(), &got) != nil {
		t.Fatalf("%s failed: %d", path, rr.Code)
	}
	return got
}

func until(t *testing.T, g *gate, want status) {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for g.snapshot() != want {
		if time.Now().After(end) {
			t.Fatalf("got %+v want %+v", g.snapshot(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

type watchedBody struct{ read atomic.Bool }

func (b *watchedBody) Read([]byte) (int, error) { b.read.Store(true); return 0, io.EOF }

func TestQueue(t *testing.T) {
	var calls atomic.Int32
	var healthy atomic.Bool
	g := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			if !healthy.Load() {
				http.Redirect(w, r, "/login", 302)
			}
			return
		}
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("X-Forwarded-For") != "203.0.113.9" || r.Host != "example.com" {
			t.Error("changed credentials or forwarding headers")
		}
		w.WriteHeader(201)
	})
	if !check(t, g, "/resume", 503).Paused {
		t.Fatal("opened on redirect")
	}
	b := &watchedBody{}
	r := httptest.NewRequest("POST", "/generate", b)
	r.Header.Set("Authorization", "Bearer test")
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	rr := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); g.ServeHTTP(rr, r) }()
	until(t, g, status{Paused: true, Pending: 1})
	full := httptest.NewRecorder()
	g.ServeHTTP(full, httptest.NewRequest("POST", "/more", b))
	if full.Code != 503 || b.read.Load() || calls.Load() != 0 {
		t.Fatal("bad queue admission")
	}
	healthy.Store(true)
	check(t, g, "/resume", 200)
	<-done
	if rr.Code != 201 || calls.Load() != 1 || !b.read.Load() {
		t.Fatal("forward failed")
	}
	check(t, g, "/pause", 200)
	if check(t, g, "/status", 200) != (status{Paused: true}) {
		t.Fatal("unexpected counters")
	}
}

func TestCancelAndExpiry(t *testing.T) {
	g := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Error("canceled request reached backend")
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &watchedBody{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/", b).WithContext(ctx))
	}()
	until(t, g, status{Paused: true, Pending: 1})
	cancel()
	<-done
	g.wait = time.Millisecond
	rr := httptest.NewRecorder()
	g.ServeHTTP(rr, httptest.NewRequest("POST", "/", b))
	if rr.Code != 503 || b.read.Load() {
		t.Fatal("queue timeout failed")
	}
	check(t, g, "/resume", 200)
}

func TestPauseDuringProbe(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	g := setup(t, func(w http.ResponseWriter, r *http.Request) { close(entered); <-release })
	done := make(chan bool)
	go func() { done <- g.resume(context.Background()) }()
	<-entered
	g.pause()
	close(release)
	if <-done || !g.snapshot().Paused {
		t.Fatal("stale probe reopened gate")
	}
}

func TestNoReplay(t *testing.T) {
	var n atomic.Int32
	g := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			return
		}
		n.Add(1)
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	check(t, g, "/resume", 200)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/submit", nil)
	r.Header.Set("Idempotency-Key", "once")
	g.ServeHTTP(rr, r)
	if rr.Code != 502 || n.Load() != 1 {
		t.Fatal("unexpected retry or response")
	}
}

func TestOpenStreams(t *testing.T) {
	release := make(chan struct{})
	g := setup(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			c, rw, _ := w.(http.Hijacker).Hijack()
			defer c.Close()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			rw.Flush()
			io.Copy(c, c)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: test\n\n")
			w.(http.Flusher).Flush()
			<-release
		}
	})
	check(t, g, "/resume", 200)
	srv := httptest.NewServer(g)
	defer srv.Close()
	defer close(release)
	client := srv.Client()
	client.Timeout = 4 * time.Second
	events, err := client.Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Body.Close()
	if line, _ := bufio.NewReader(events.Body).ReadString('\n'); line != "data: test\n" {
		t.Fatal("SSE not flushed")
	}
	req, _ := http.NewRequest("GET", srv.URL+"/ws", nil)
	req.Header.Set("Connection", "keep-alive, Upgrade")
	req.Header.Set("Upgrade", "websocket")
	// The client's timeout wrapper hides the upgraded body's Write method.
	client.Timeout = 0
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	res, err := client.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 101 {
		t.Fatal(res.StatusCode)
	}
	if got := check(t, g, "/pause", 200); got != (status{Paused: true, Active: 1, Streams: 1}) {
		t.Fatal(got)
	}
	rw := res.Body.(io.ReadWriter)
	rw.Write([]byte("ok"))
	b := make([]byte, 2)
	if _, err := io.ReadFull(rw, b); err != nil || string(b) != "ok" {
		t.Fatal("upgrade interrupted")
	}
	res.Body.Close()
	until(t, g, status{Paused: true, Active: 1})
}
