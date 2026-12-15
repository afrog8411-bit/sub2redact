// Command sub2handoff runs behind a trusted local proxy which sanitizes
// forwarding headers. Only the Unix socket exposes the maintenance API.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var silent = log.New(io.Discard, "", 0)

type status struct {
	Paused  bool `json:"paused"`
	Active  int  `json:"active"`
	Streams int  `json:"streams"`
	Pending int  `json:"pending"`
}

type gate struct {
	proxy      *httputil.ReverseProxy
	health     string
	targetPort int
	wait       time.Duration
	limit      int

	mu         sync.Mutex
	state      status
	ready      chan struct{}
	generation uint64
}

func newGate(target string, wait time.Duration, limit int) *gate {
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{DisableKeepAlives: true, ExpectContinueTimeout: time.Second},
		ErrorLog:  silent,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "handoff: backend unavailable", http.StatusBadGateway)
		},
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = target
			p.Out.URL.User = nil
			// Keep Host and the trusted frontend's chain unchanged, just as
			// if it had contacted the application directly.
			for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				if values := p.In.Header.Values(name); len(values) > 0 {
					p.Out.Header[name] = values
				}
			}
		},
	}
	_, port, _ := net.SplitHostPort(target)
	number, _ := strconv.Atoi(port)
	return &gate{targetPort: number, proxy: proxy, health: "http://" + target + "/health", wait: wait, limit: limit, state: status{Paused: true}, ready: make(chan struct{})}
}

func (g *gate) snapshot() status {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

func (g *gate) pause() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.generation++ // invalidate even an in-flight probe while already paused
	if !g.state.Paused {
		g.state.Paused = true
		g.ready = make(chan struct{})
	}
}

func (g *gate) resume(ctx context.Context) bool {
	g.mu.Lock()
	id := g.generation
	g.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.health, nil)
	if err != nil {
		return false
	}
	// A redirect to a login page is not a successful health check.
	res, err := g.proxy.Transport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	g.mu.Lock()
	defer g.mu.Unlock()
	if res.StatusCode != http.StatusOK || id != g.generation || ctx.Err() != nil {
		return false
	}
	if g.state.Paused {
		g.state.Paused = false
		close(g.ready)
	}
	return true
}

func (g *gate) control() http.Handler {
	mux := http.NewServeMux()
	respond := func(w http.ResponseWriter, code int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(struct {
			status
			TargetPort int `json:"target_port"`
		}{g.snapshot(), g.targetPort})
	}
	mux.HandleFunc("POST /pause", func(w http.ResponseWriter, r *http.Request) { g.pause(); respond(w, 200) })
	mux.HandleFunc("POST /resume", func(w http.ResponseWriter, r *http.Request) {
		if !g.resume(r.Context()) {
			respond(w, 503)
			return
		}
		respond(w, 200)
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { respond(w, 200) })
	return mux
}

func isWebSocket(h http.Header) bool {
	if !strings.EqualFold(h.Get("Upgrade"), "websocket") {
		return false
	}
	for _, v := range h.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

type connKey struct{}

// Admit and count under the same lock as pause. A second pause can win
// before a woken waiter runs, so always recheck with the original deadline.
func (g *gate) admit(r *http.Request, count *int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state.Paused {
		if g.state.Pending >= g.limit {
			return "handoff: queue full"
		}
		g.state.Pending++
		defer func() { g.state.Pending-- }()
		ctx, cancel := context.WithTimeout(r.Context(), g.wait)
		defer cancel()
		for g.state.Paused && ctx.Err() == nil {
			ready := g.ready
			g.mu.Unlock()
			select {
			case <-ready:
			case <-ctx.Done():
			}
			g.mu.Lock()
		}
		if ctx.Err() != nil {
			return "handoff: wait expired"
		}
		if c, ok := r.Context().Value(connKey{}).(*net.TCPConn); ok && disconnected(c) {
			return "handoff: disconnected"
		}
	}
	if r.Context().Err() != nil {
		return "handoff: canceled"
	}
	*count++
	return ""
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	count := &g.state.Active
	if isWebSocket(r.Header) {
		count = &g.state.Streams
	}
	if why := g.admit(r, count); why != "" {
		w.Header().Set("Connection", "close")
		http.Error(w, why, http.StatusServiceUnavailable)
		return
	}
	defer func() { g.mu.Lock(); *count--; g.mu.Unlock() }()
	g.proxy.ServeHTTP(w, r)
}

func loopback(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }

func run(listen, target int, path string, wait, limit int) bool {
	if listen < 1 || listen > 65535 || target < 1 || target > 65535 || listen == target || !filepath.IsAbs(path) || wait < 0 || int64(wait) > int64((1<<63-1)/time.Second) || limit < 0 {
		return false
	}
	data, err := net.Listen("tcp4", loopback(listen))
	if err != nil {
		return false
	}
	defer data.Close()
	ctl, err := listenControl(path)
	if err != nil {
		return false
	}
	defer ctl.Close()
	if os.Chmod(path, 0600) != nil {
		return false
	}
	gate := newGate(loopback(target), time.Duration(wait)*time.Second, limit)
	front := &http.Server{Handler: gate, ErrorLog: silent, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey{}, c) }}
	admin := &http.Server{Handler: gate.control(), ErrorLog: silent, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	done := make(chan struct{}, 2)
	go func() { _ = front.Serve(data); done <- struct{}{} }()
	go func() { _ = admin.Serve(ctl); done <- struct{}{} }()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	select {
	case <-done:
		return false
	case <-sig:
		return true
	}
}

func main() {
	listen := flag.Int("listen", 0, "loopback listen port")
	target := flag.Int("target", 0, "loopback backend port")
	path := flag.String("control", "", "absolute Unix socket path in private directory")
	wait := flag.Int("max-wait", 30, "maximum queued seconds")
	limit := flag.Int("max-pending", 64, "maximum queued requests")
	flag.Parse()
	if flag.NArg() != 0 || !run(*listen, *target, *path, *wait, *limit) {
		fmt.Fprintln(os.Stderr, "sub2handoff: invalid configuration or listener failure")
		os.Exit(1)
	}
}
