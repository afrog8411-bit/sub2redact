package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrivacyHeaderEgress(t *testing.T) {
	const mailbox = "synthetic-ua@outlook.com"
	const path = "/v1/chat/completions"
	for _, name := range []string{"User-Agent", "Accept-Language", "X-Stainless-Runtime", "Originator", "OpenAI-Beta", "Anthropic-Beta"} {
		t.Run(name, func(t *testing.T) {
			route := gin.New()
			called := false
			route.POST(path, PrivacyResponse(), PrivacyWithPolicy(privacy.NewEngine(nil), func(context.Context, int64, int64) (string, int64, error) { return "standard", 0, nil }), func(c *gin.Context) { called = true; c.Status(204) })
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"fixture","messages":[{"role":"user","content":"ok"}]}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Add(name, "safe")
			req.Header.Add(name, mailbox)
			w := httptest.NewRecorder()
			route.ServeHTTP(w, req)
			require.False(t, called)
			require.Equal(t, 403, w.Code)
			require.NotContains(t, w.Body.String(), mailbox)
		})
	}
}

func TestPrivacySessionMetadata(t *testing.T) {
	const raw = "synthetic-id@outlook.com"
	e := privacy.NewEngine(nil)
	scoped := func(user, key int64) http.Header {
		r := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		for _, h := range []string{"session_id", "conversation_id", "X-Claude-Code-Session-Id", "X-Codex-Window-Id", "X-Codex-Installation-Id", "X-Codex-Turn-State", "X-Codex-Turn-Metadata", "X-Client-Request-ID", "X-Request-ID", "Baggage", "Traceparent", "Referer", "Cookie"} {
			r.Header.Set(h, raw)
		}
		r.Header.Set("Content-Type", "application/json; comment="+raw)
		r.Header.Set("Authorization", "Bearer fixture-key")
		r.Header.Set("X-Forwarded-For", "192.0.2.7")
		r.Header.Set("User-Agent", "codex_cli_rs/0.172.0")
		require.True(t, protectRequestHeaders(e, r, user, key))
		for _, values := range r.Header {
			require.NotContains(t, strings.Join(values, " "), raw)
		}
		require.Equal(t, "application/json", r.Header.Get("Content-Type"))
		require.Equal(t, "Bearer fixture-key", r.Header.Get("Authorization"))
		require.Equal(t, "192.0.2.7", r.Header.Get("X-Forwarded-For"))
		require.Equal(t, "codex_cli_rs/0.172.0", r.UserAgent())
		return r.Header
	}
	h := scoped(1, 2)
	require.NotEmpty(t, h.Get("Session_Id"))
	require.NotEqual(t, h.Get("Session_Id"), h.Get("Conversation_Id"))
	require.Equal(t, h, scoped(1, 2))
	require.NotEqual(t, h.Get("Session_Id"), scoped(2, 2).Get("Session_Id"))
	require.NotEqual(t, h.Get("Session_Id"), scoped(1, 3).Get("Session_Id"))
}

func TestPrivacyCorrelationBeforeLog(t *testing.T) {
	router := gin.New()
	router.Use(PrivacyCorrelation(), RequestLogger())
	const marker = "private-user@example.org"
	for _, path := range []string{"/api/v1/auth/login", "/v1/messages", "/v1/chat/completions", "/backend-api/codex/responses"} {
		router.POST(path, func(c *gin.Context) { c.Status(204) })
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set(requestIDHeader, marker)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if strings.HasPrefix(path, "/api/") {
			require.Equal(t, marker, w.Header().Get(requestIDHeader))
		} else {
			require.NotEmpty(t, w.Header().Get(requestIDHeader))
			require.NotEqual(t, marker, w.Header().Get(requestIDHeader))
		}
	}
}
