package middleware

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/Wei-Shaw/sub2api/internal/privstats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const privacyStateKey = "sub2redact.chat.writer"

type chatState struct {
	writer   *privacy.Writer
	exchange *privacy.Exchange
}

var googleModelAction = regexp.MustCompile(`^/([a-zA-Z0-9][a-zA-Z0-9._-]{0,159}):(generateContent|streamGenerateContent|countTokens)$`)

// Only retain streaming negotiation after Google authentication. Drop query
// credentials instead of propagating them in retry URLs.
func googleQuery(c *gin.Context) bool {
	req := c.Request
	q, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return false
	}
	for name, values := range q {
		if len(values) != 1 || values[0] == "" {
			return false
		}
		switch name {
		case "key":
			q.Del(name)
		case "alt":
			if values[0] != "json" && (values[0] != "sse" || !strings.HasSuffix(c.Param("modelAction"), ":streamGenerateContent")) {
				return false
			}
		default:
			return false
		}
	}
	req.URL.RawQuery = q.Encode()
	req.RequestURI = req.URL.RequestURI()
	return true
}

func privacyProtocol(c *gin.Context) string {
	if c.Request.Method != http.MethodPost {
		return ""
	}
	switch c.FullPath() {
	case "/v1/images/generations", "/images/generations":
		return "image_generation"
	case "/v1/images/edits", "/images/edits":
		return "image_edit"
	case "/v1beta/models/*modelAction", "/antigravity/v1beta/models/*modelAction":
		if c.Request.URL.RawPath == "" && googleModelAction.MatchString(c.Param("modelAction")) {
			return "gemini"
		}
	case "/v1/chat/completions", "/chat/completions":
		return "chat"
	case "/v1/responses", "/responses", "/backend-api/codex/responses":
		return "responses"
	case "/v1/responses/*subpath", "/responses/*subpath", "/backend-api/codex/responses/*subpath":
		// Only the exact counting path is approved on these wildcard routes.
		// Do not let decoded aliases or normalized suffixes select generation.
		u := c.Request.URL
		path := strings.TrimSuffix(c.FullPath(), "/*subpath") + "/input_tokens"
		if c.Param("subpath") == "/input_tokens" && u.Path == path && u.RawPath == "" && !u.ForceQuery {
			return "input_tokens"
		}
	case "/v1/messages":
		return "messages"
	case "/v1/messages/count_tokens", "/messages/count_tokens":
		return "count_tokens"
	}
	return ""
}

// PrivacyResponse wraps Ops, so the capture layer only sees masked text.
func PrivacyResponse() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("sub2redact.protected", true)
		c.Request = c.Request.WithContext(service.WithPrivacyProtection(c.Request.Context()))
		if privacyProtocol(c) == "" {
			if c.Request.Method == http.MethodGet {
				switch c.FullPath() {
				case "/v1beta/models", "/v1beta/models/:model", "/antigravity/v1beta/models", "/antigravity/v1beta/models/:model", "/v1/responses", "/responses", "/backend-api/codex/responses", "/backend-api/codex/models", "/models", "/v1/models", "/v1/usage", "/v1/sub2api/billing":
					return
				}
			}
			c.AbortWithStatusJSON(http.StatusUnprocessableEntity, gin.H{"error": gin.H{"type": "privacy_unsupported", "message": "This privacy pilot only supports approved text protocols"}})
			return
		}
		dst := c.Writer
		state := &chatState{writer: privacy.NewWriter(dst)}
		state.writer.GuardUpstreamFailure(func() bool {
			return c.GetInt(service.OpsUpstreamStatusCodeKey) >= 400
		})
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
func PrivacyRequest() gin.HandlerFunc                          { return PrivacyWithEngine(privacy.NewEngine(nil)) }
func PrivacyWithEngine(engine *privacy.Engine) gin.HandlerFunc { return PrivacyWithPolicy(engine, nil) }

type PolicyResolver func(context.Context, int64, int64) (string, int64, error)

func PrivacyWithPolicy(engine *privacy.Engine, resolve PolicyResolver) gin.HandlerFunc {
	if resolve == nil {
		return PrivacyWithMediaPolicy(engine, nil)
	}
	return PrivacyWithMediaPolicy(engine, func(ctx context.Context, uid, kid int64) (string, int64, bool, error) {
		mode, version, err := resolve(ctx, uid, kid)
		return mode, version, false, err
	})
}

type MediaPolicyResolver func(context.Context, int64, int64) (string, int64, bool, error)

func PrivacyWithMediaPolicy(engine *privacy.Engine, resolve MediaPolicyResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		protocol := privacyProtocol(c)
		if protocol == "" {
			return
		}
		started := time.Now()
		var userID, keyID int64
		if key, ok := GetAPIKeyFromContext(c); ok && key != nil {
			userID = key.UserID
			keyID = key.ID
		}
		action, count := "blocked", 0
		family := privacy.ProtocolFamily(protocol)
		defer func() { privstats.Record(userID, family, action, count, time.Since(started)) }()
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
		if req.Context().Err() != nil {
			reject(503, "privacy_unavailable")
			return
		}
		beta := family == "messages" && req.URL.RawQuery == "beta=true"
		contentType := req.Header.Get("Content-Type")
		isImage := family == "images"
		validType := c.ContentType() == "application/json" || (isImage && c.ContentType() == "multipart/form-data")
		validQuery := req.URL.RawQuery == "" || beta
		if protocol == "gemini" {
			validQuery = googleQuery(c) && engine.ClientHeaderAllowed(req.Context(), userID, strings.SplitN(c.Param("modelAction"), ":", 2)[0])
		}
		if !validType || !validQuery || len(req.Header.Values("Content-Encoding")) > 1 {
			reject(422, "privacy_unsupported")
			return
		}
		if !protectRequestHeaders(engine, req, userID, keyID) {
			reject(403, "privacy_blocked")
			return
		}
		limit := int64(privacy.MaxChatBytes)
		// Keep the small overflow probe for unknown-length and compressed text.
		if isImage || (req.ContentLength > limit && req.Header.Get("Content-Encoding") == "") {
			limit = privacy.MaxMediaBytes
		}
		if req.ContentLength > limit || (req.ContentLength > privacy.MaxChatBytes && !httputil.BodyFitsMemoryLimit(req.Context(), req.ContentLength)) {
			reject(413, "privacy_too_large")
			return
		}
		raw, err := httputil.ReadRequestBodyWithLimits(req, limit, limit)
		if err != nil {
			if !RejectRequestBodyReadError(c, "privacy", err) {
				AbortWithRequestBodyReadFailure(c, "privacy", err)
			}
			return
		}
		if int64(len(raw)) > limit {
			reject(413, "privacy_too_large")
			return
		}
		if RejectRequestBodyMemoryOverload(c, httputil.ReserveRequestBodyMemory(req.Context(), limit)) {
			return
		}
		var x *privacy.Exchange
		mode, version := "standard", int64(0)
		if resolve != nil {
			var resolveErr error
			var ocr bool
			ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
			mode, version, ocr, resolveErr = resolve(ctx, userID, keyID)
			// Check before cancel: a resolver may return a stale success after its deadline.
			deadline, _ := ctx.Deadline()
			expired := ctx.Err() != nil || !time.Now().Before(deadline)
			cancel()
			if resolveErr != nil || expired {
				reject(503, "privacy_unavailable")
				return
			}
			if ocr {
				req = req.WithContext(privacy.WithImageOCR(req.Context()))
				c.Request = req
			}
		}
		if isImage {
			var ct string
			_, ct, x, err = engine.PrepareImageContext(req.Context(), raw, contentType, protocol, userID, keyID, mode, version)
			if err == nil {
				req.Header.Set("Content-Type", ct)
				req.Form = nil
				req.PostForm = nil
				req.MultipartForm = nil
			}
		} else if resolve == nil {
			x, err = engine.PrepareContext(req.Context(), protocol, raw, userID, keyID)
		} else {
			x, err = engine.PreparePolicyContext(req.Context(), protocol, raw, userID, keyID, mode, version)
		}
		if errors.Is(err, privacy.ErrImageUnread) {
			reject(422, "privacy_image_unreadable")
			return
		}
		if errors.Is(err, privacy.ErrOCRBusy) {
			c.Header("Retry-After", "1")
			reject(503, "privacy_ocr_busy")
			return
		}
		if errors.Is(err, privacy.ErrUnavailable) {
			reject(503, "privacy_unavailable")
			return
		}
		if errors.Is(err, privacy.ErrBlocked) {
			reject(403, "privacy_blocked")
			return
		}
		if errors.Is(err, privacy.ErrLegacyToolHistory) {
			c.Header("X-Sub2Redact-Error", "privacy_legacy_tool_history")
			c.AbortWithStatusJSON(422, gin.H{"error": gin.H{
				"type":    "privacy_legacy_tool_history",
				"message": "Resend complete history with original tool arguments from trusted local records, or start a new conversation.",
			}})
			return
		}
		if err != nil {
			reject(422, "privacy_unsupported")
			return
		}
		if req.Context().Err() != nil {
			x.Close()
			reject(503, "privacy_unavailable")
			return
		}
		count = x.Count()
		action = "checked"
		if count > 0 {
			action = "masked"
		}
		state.exchange = x
		// Counting returns usage only. Never restore an echoed marker as text.
		if protocol == "count_tokens" || protocol == "input_tokens" || (protocol == "gemini" && strings.HasSuffix(c.Param("modelAction"), ":countTokens")) {
			state.writer.Bind(&privacy.Exchange{Protocol: protocol})
		} else {
			state.writer.Bind(x)
		}
		sanitized := x.Body
		if delta := limit - int64(len(sanitized)); delta >= 0 {
			httputil.ReleaseRequestBodyMemory(req.Context(), delta)
		} else if RejectRequestBodyMemoryOverload(c, httputil.ReserveRequestBodyMemory(req.Context(), -delta)) {
			return
		}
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
