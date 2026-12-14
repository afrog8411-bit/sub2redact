package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/privstats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"net/http"
)

func PrivacySummary(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	stats, err := privstats.Read(c.Request.Context(), subject.UserID)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Privacy statistics unavailable")
		return
	}
	response.Success(c, stats)
}
