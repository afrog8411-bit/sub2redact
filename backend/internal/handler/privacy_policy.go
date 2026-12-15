package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/privstats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func policyUser(c *gin.Context) int64 {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return 0
	}
	return subject.UserID
}

func PrivacyPolicies(c *gin.Context) {
	uid := policyUser(c)
	if uid == 0 {
		return
	}
	data, err := privstats.ListPolicies(c.Request.Context(), uid)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Privacy policies unavailable")
		return
	}
	response.Success(c, data)
}

func UpdatePrivacyPolicy(c *gin.Context) {
	uid := policyUser(c)
	if uid == 0 {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid API key ID")
		return
	}
	var body struct {
		Mode     string          `json:"mode"`
		ImageOCR json.RawMessage `json:"image_ocr"`
		Version  *int64          `json:"version"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || body.Version == nil || decoder.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "Invalid privacy policy")
		return
	}
	var imageOCR *bool
	if body.ImageOCR != nil && (json.Unmarshal(body.ImageOCR, &imageOCR) != nil || imageOCR == nil) {
		response.BadRequest(c, "Invalid image OCR choice")
		return
	}
	key, err := privstats.SaveMediaPolicy(c.Request.Context(), uid, id, body.Mode, *body.Version, imageOCR)
	switch {
	case err == nil:
		response.Success(c, key)
	case errors.Is(err, privstats.ErrInvalidPolicy):
		response.BadRequest(c, "Invalid privacy policy")
	case errors.Is(err, sql.ErrNoRows):
		response.NotFound(c, "API key not found")
	case errors.Is(err, privstats.ErrPolicyConflict):
		response.Error(c, http.StatusConflict, "Privacy policy changed. Refresh and try again.")
	case errors.Is(err, privstats.ErrImageOCRUnavailable):
		response.Error(c, http.StatusServiceUnavailable, "Image OCR unavailable")
	case errors.Is(err, privstats.ErrEnhancedUnavailable):
		response.Error(c, http.StatusServiceUnavailable, "Enhanced privacy unavailable")
	default:
		response.Error(c, http.StatusServiceUnavailable, "Privacy policies unavailable")
	}
}
