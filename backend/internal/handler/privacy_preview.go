package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const previewTextLimit = 4096

type previewResult struct {
	Action string `json:"action"`
	Text   string `json:"text"`
	Items  int    `json:"items"`
}

func PrivacyPreview(engine *privacy.Engine, getKey func(context.Context, int64) (*service.APIKey, error), resolve middleware.PolicyResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Authentication required")
			return
		}
		var input struct {
			KeyID int64  `json:"key_id"`
			Text  string `json:"text"`
		}
		// Allow JSON Unicode escapes while bounding the wire size before decoding.
		raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 6*previewTextLimit+1024))
		if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &input) != nil || input.KeyID <= 0 || len(input.Text) > previewTextLimit || strings.TrimSpace(input.Text) == "" {
			response.BadRequest(c, "Expected a key ID and 1-4096 bytes of text")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()
		key, err := getKey(ctx, input.KeyID)
		if err != nil || key == nil || key.ID != input.KeyID || key.UserID != subject.UserID || !key.IsActive() || key.IsExpired() || key.IsQuotaExhausted() {
			response.NotFound(c, "API key unavailable")
			return
		}
		unavailable := func() { response.Error(c, http.StatusServiceUnavailable, "Privacy preview unavailable") }
		mode, version, err := resolve(ctx, subject.UserID, key.ID)
		if err != nil {
			unavailable()
			return
		}
		body, err := json.Marshal(gin.H{"model": "preview", "messages": []gin.H{{"role": "user", "content": input.Text}}})
		if err != nil {
			unavailable()
			return
		}
		x, err := engine.PreparePolicyContext(ctx, "chat", body, subject.UserID, key.ID, mode, version)
		if errors.Is(err, privacy.ErrBlocked) {
			response.Success(c, previewResult{Action: "blocked"})
			return
		}
		if err != nil {
			unavailable()
			return
		}
		defer x.Close()
		content := gjson.GetBytes(x.Body, "messages.0.content")
		if content.Type != gjson.String {
			unavailable()
			return
		}
		result := previewResult{Action: "checked", Text: content.Str, Items: x.Count()}
		if x.Active() {
			result.Action = "masked"
		}
		response.Success(c, result)
	}
}
