package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/drain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// PrivacyWebSocket runs behind GET authentication. Every turn goes through the
// complete POST chain, including fresh admission, authentication and masking.
func PrivacyWebSocket(relay ...gin.HandlerFunc) gin.HandlerFunc {
	paths := []string{"/responses", "/v1/responses", "/backend-api/codex/responses"}
	posts := gin.New()
	posts.ForwardedByClientIP = false
	for _, path := range paths {
		posts.POST(path, relay...)
	}
	return func(c *gin.Context) {
		r := c.Request
		if r.Method != http.MethodGet || !slices.Contains(paths, r.URL.Path) || r.URL.RawQuery != "" {
			c.AbortWithStatus(http.StatusUnprocessableEntity)
			return
		}
		conn, err := websocket.Accept(c.Writer, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(privacy.MaxChatBytes)
		// Use the outer router's proxy settings. Never inherit its request scopes,
		// pooled gin.Context or body budget across turns.
		base := r.Clone(context.Background())
		base.RemoteAddr = net.JoinHostPort(ip.GetSecurityClientIP(c, false), "0")
		base.Method = http.MethodPost
		base.Body = nil
		base.TransferEncoding = nil
		base.Trailer = nil
		for key := range base.Header {
			if strings.HasPrefix(strings.ToLower(key), "sec-websocket-") {
				base.Header.Del(key)
			}
		}
		for _, key := range []string{"Connection", "Upgrade", "Content-Encoding", "Content-Length", "Transfer-Encoding", "Content-MD5", "Digest", "Accept-Encoding", requestIDHeader, clientRequestIDHeader, "Idempotency-Key"} {
			base.Header.Del(key)
		}
		base.Header.Set("Content-Type", "application/json")
		base.Header.Set("Accept", "text/event-stream")
		var active *privacyWSTurn
		stopping, force := drain.Signals(r.Context())
		// Publish each admitted turn before the drain callback can decide
		// the socket is idle. Only the read loop owns active.
		var turnMu sync.Mutex
		var lastDone <-chan struct{}
		stopClose := context.AfterFunc(stopping, func() {
			turnMu.Lock()
			done := lastDone
			turnMu.Unlock()
			if done != nil {
				<-done
			}
			_ = conn.Close(websocket.StatusServiceRestart, "server restarting; reconnect")
		})
		defer stopClose()
		// The reader can be waiting on a cancelled turn instead of conn.Read.
		stopForce := context.AfterFunc(force, func() { _ = conn.CloseNow() })
		defer stopForce()
		defer func() {
			if active != nil {
				active.cancel()
				<-active.done
			}
		}()
		for {
			kind, raw, err := conn.Read(force)
			if err != nil {
				return
			}
			if kind != websocket.MessageText {
				conn.Close(websocket.StatusUnsupportedData, "text required")
				return
			}
			body, cancel := privacyWSBody(raw)
			if active != nil && active.terminal.Load() {
				<-active.done
				active = nil
			}
			switch {
			case cancel && active != nil:
				active.cancel()
				<-active.done
				active = nil
			case body == nil:
				if privacyWSError(conn, 422, "privacy_unsupported") != nil {
					return
				}
			case active != nil:
				if privacyWSError(conn, 409, "response_in_progress") != nil {
					return
				}
			default:
				turnMu.Lock()
				if stopping.Err() != nil {
					turnMu.Unlock()
					// Keep reading for the close handshake.
					continue
				}
				done := make(chan struct{})
				lastDone = done
				turnMu.Unlock()
				ctx, stop := context.WithCancel(force)
				req := base.Clone(ctx)
				req.Body = io.NopCloser(bytes.NewReader(body))
				req.ContentLength = int64(len(body))
				req.Header.Set("Content-Length", strconv.Itoa(len(body)))
				active = &privacyWSTurn{conn: conn, ctx: ctx, cancel: stop, done: done, header: make(http.Header)}
				go active.serve(posts, req)
			}
		}
	}
}

// Only a full-history create or a cancel is meaningful without server state.
// Keep nested JSON intact for the native schema and duplicate key checks.
func privacyWSBody(raw []byte) ([]byte, bool) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, false
	}
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, false
	}
	fields := map[string]json.RawMessage{}
	valid := true
	root.ForEach(func(k, v gjson.Result) bool {
		if _, seen := fields[k.Str]; seen || len(fields) >= 64 || k.Str == "previous_response_id" || k.Str == "conversation" {
			valid = false
			return false
		}
		fields[k.Str] = json.RawMessage(v.Raw)
		return true
	})
	if !valid {
		return nil, false
	}
	switch root.Get("type").Str {
	case "response.cancel":
		return nil, true
	case "response.create":
		if fields["input"] == nil {
			return nil, false
		}
		delete(fields, "type")
		fields["stream"] = json.RawMessage("true")
		body, err := json.Marshal(fields)
		if err == nil && len(body) <= privacy.MaxChatBytes {
			return body, false
		}
	}
	return nil, false
}

func privacyWSSend(conn *websocket.Conn, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, data)
}

func privacyWSError(conn *websocket.Conn, status int, code string) error {
	data, _ := json.Marshal(gin.H{"type": "error", "status": status, "error": gin.H{"type": code, "code": code, "message": code}})
	return privacyWSSend(conn, data)
}

type privacyWSTurn struct {
	conn       *websocket.Conn
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	terminal   atomic.Bool
	header     http.Header
	status     int
	line, data []byte
	failed     bool
}

func (w *privacyWSTurn) serve(posts http.Handler, req *http.Request) {
	defer close(w.done)
	defer w.cancel()
	defer func() {
		// This goroutine runs outside the server's recovery middleware. Never log
		// panic values, upstream error bodies or raw events.
		panicked := recover() != nil
		legacy := w.status == 422 && w.header.Get("X-Sub2Redact-Error") == "privacy_legacy_tool_history"
		w.line, w.data, w.header = nil, nil, nil
		if w.terminal.Swap(true) {
			return
		}
		switch {
		case w.ctx.Err() != nil:
			privacyWSSend(w.conn, []byte(`{"type":"response.cancelled","response":{"status":"cancelled"}}`))
		case !panicked && legacy:
			privacyWSError(w.conn, 422, "privacy_legacy_tool_history")
		case !panicked && w.status >= 400 && w.status <= 599:
			privacyWSError(w.conn, w.status, "request_rejected")
		default:
			privacyWSError(w.conn, 502, "response_stream_error")
		}
	}()
	posts.ServeHTTP(w, req)
	if !w.failed && !w.terminal.Load() {
		_, _ = w.Write([]byte("\n\n"))
	}
}

func (w *privacyWSTurn) Header() http.Header { return w.header }

func (w *privacyWSTurn) WriteHeader(code int) { w.status = code }

func (w *privacyWSTurn) Flush() {}

func (w *privacyWSTurn) CloseNotify() <-chan bool {
	ch := make(chan bool)
	context.AfterFunc(w.ctx, func() { close(ch) })
	return ch
}

const privacyWSMaxEvent = 8 << 20

var errPrivacyWSStream = errors.New("invalid responses stream")

func (w *privacyWSTurn) Write(p []byte) (int, error) {
	n := len(p)
	media, _, _ := strings.Cut(w.header.Get("Content-Type"), ";")
	if w.status != http.StatusOK || media != "text/event-stream" {
		return n, nil
	}
	for len(p) > 0 && !w.terminal.Load() {
		if w.ctx.Err() != nil {
			return 0, w.ctx.Err()
		}
		part, rest, complete := bytes.Cut(p, []byte("\n"))
		if w.failed || len(w.line)+len(w.data)+len(part) > privacyWSMaxEvent {
			w.failed = true
			return 0, errPrivacyWSStream
		}
		w.line = append(w.line, part...)
		if !complete {
			break
		}
		p = rest
		line := bytes.TrimSuffix(w.line, []byte("\r"))
		w.line = w.line[:0]
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			w.data = append(w.data, data...)
			w.data = append(w.data, '\n')
		} else if len(line) == 0 && len(w.data) > 0 {
			if err := w.emit(bytes.TrimSpace(w.data)); err != nil {
				w.failed = true
				return 0, err
			}
			w.data = w.data[:0]
		}
	}
	return n, nil
}

func (w *privacyWSTurn) emit(data []byte) error {
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return nil
	}
	if !utf8.Valid(data) || !json.Valid(data) {
		return errPrivacyWSStream
	}
	switch typ := gjson.GetBytes(data, "type").Str; typ {
	case "error":
		return errPrivacyWSStream
	case "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
		w.terminal.Store(true)
	default:
		if !strings.HasPrefix(typ, "response.") {
			return errPrivacyWSStream
		}
	}
	return privacyWSSend(w.conn, data)
}
