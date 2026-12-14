package middleware

import (
	"errors"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/gin-gonic/gin"
)

const privacyStateKey = "sub2redact.chat.writer"

type chatState struct {
	writer   *privacy.Writer
	exchange *privacy.Exchange
}

func isChatRequest(c *gin.Context) bool {
	path := c.FullPath()
	return c.Request.Method == http.MethodPost && (path == "/v1/chat/completions" || path == "/chat/completions")
}

// PrivacyResponse wraps Ops, so the capture layer only sees masked text.
func PrivacyResponse() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isChatRequest(c) {
			if c.Request.Method == http.MethodGet {
				switch c.FullPath() {
				case "/models", "/v1/models", "/v1/usage", "/v1/sub2api/billing":
					return
				}
			}
			c.AbortWithStatusJSON(http.StatusUnprocessableEntity, gin.H{"error": gin.H{"type": "privacy_unsupported", "message": "This privacy pilot only supports text Chat Completions"}})
			return
		}
		dst := c.Writer
		state := &chatState{writer: privacy.NewWriter(dst)}
		c.Set(privacyStateKey, state)
		c.Writer = state.writer
		defer func() {
			c.Writer = dst
			if state.exchange != nil {
				state.exchange.Close()
			}
			c.Set(privacyStateKey, nil)
		}()
		c.Next()
		if err := state.writer.Finish(); err != nil {
			c.Abort()
			if !dst.Written() {
				c.AbortWithStatus(http.StatusBadGateway)
			}
		}
	}
}

// PrivacyRequest runs after authentication and before any model routing read.
func PrivacyRequest() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isChatRequest(c) {
			return
		}
		reject := func(status int, code string) {
			c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"type": code, "message": code}})
		}
		value, _ := c.Get(privacyStateKey)
		state, ok := value.(*chatState)
		if !ok || state == nil {
			reject(503, "privacy_unavailable")
			return
		}
		req := c.Request
		if c.ContentType() != "application/json" || req.URL.RawQuery != "" || len(req.Header.Values("Content-Encoding")) > 1 {
			reject(422, "privacy_unsupported")
			return
		}
		if req.ContentLength > privacy.MaxChatBytes {
			reject(413, "privacy_too_large")
			return
		}
		raw, err := httputil.ReadRequestBodyWithPrealloc(req)
		if err != nil {
			if !RejectRequestBodyReadError(c, "privacy", err) {
				AbortWithRequestBodyReadFailure(c, "privacy", err)
			}
			return
		}
		if len(raw) > privacy.MaxChatBytes {
			reject(413, "privacy_too_large")
			return
		}
		if RejectRequestBodyMemoryOverload(c, httputil.ReserveRequestBodyMemory(req.Context(), privacy.MaxChatBytes)) {
			return
		}
		x, err := privacy.PrepareChat(raw)
		if errors.Is(err, privacy.ErrBlocked) {
			reject(403, "privacy_blocked")
			return
		}
		if err != nil {
			reject(422, "privacy_unsupported")
			return
		}
		state.exchange = x
		state.writer.Bind(x)
		sanitized := x.Body
		httputil.ReleaseRequestBodyMemory(req.Context(), int64(privacy.MaxChatBytes-len(sanitized)))
		requestmodel.ResetRequestBody(req, sanitized)
		req.GetBody = func() (io.ReadCloser, error) { return httputil.NewPrereadBody(sanitized), nil }
		req.TransferEncoding = nil
		req.Header.Del("Content-Encoding")
		req.Header.Del("Transfer-Encoding")
		req.Header.Del("Content-MD5")
		req.Header.Del("Digest")
		c.Set(gin.BodyBytesKey, sanitized)
	}
}
