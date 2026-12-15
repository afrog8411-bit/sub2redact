package middleware

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/gin-gonic/gin"
)

// PrivacyCorrelation runs before RequestLogger and SessionBindingContext. The
// gateway assigns its own correlation IDs; never echo a client value into logs.
func PrivacyCorrelation() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.FullPath()
		if privacyProtocol(c) == "" && !(c.Request.Method == http.MethodGet && (path == "/v1/responses" || path == "/responses" || path == "/backend-api/codex/responses")) {
			return
		}
		c.Request.Header.Del(requestIDHeader)
		c.Request.Header.Del(clientRequestIDHeader)
	}
}

// Authentication and forwarded-IP checks have already run. Preserve the local
// network/security context, but constrain SDK metadata before any upstream,
// usage recorder or retry can see it. Never change client identity to pass a gate.
func protectRequestHeaders(engine *privacy.Engine, req *http.Request, userID, keyID int64) bool {
	if engine == nil {
		return false
	}
	remaining := 16 << 10
	for raw, values := range req.Header {
		name := strings.ToLower(raw)
		switch name {
		case "x-request-id", "x-client-request-id", "baggage", "traceparent", "tracestate", "x-codex-turn-metadata", "x-codex-turn-state", "cookie", "referer":
			delete(req.Header, raw)
		case "session_id", "conversation_id", "x-claude-code-session-id", "x-codex-window-id", "x-codex-installation-id":
			if len(values) != 1 || len(values[0]) > 1024 {
				return false
			}
			if userID <= 0 || keyID <= 0 || strings.TrimSpace(values[0]) == "" {
				delete(req.Header, raw)
				continue
			}
			req.Header[raw] = []string{engine.ClientScopeID(userID, keyID, name, values[0])}
		case "content-type":
			if len(values) != 1 {
				return false
			}
			req.Header[raw] = []string{"application/json"}
		default:
			// Do not scan authentication material, IP ACL inputs or transport
			// fields. Unknown X-Stainless fields are treated like other SDK hints.
			if name == "authorization" || name == "x-api-key" || name == "x-goog-api-key" ||
				name == "content-length" || name == "content-encoding" || name == "transfer-encoding" ||
				name == "connection" || name == "x-forwarded-for" || name == "x-real-ip" {
				continue
			}
			for _, v := range values {
				remaining -= len(v) + len(name)
				if remaining < 0 || !engine.ClientHeaderAllowed(req.Context(), userID, v) {
					return false
				}
			}
		}
	}
	return true
}
