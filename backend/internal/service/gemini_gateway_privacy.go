package service

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

// Keep credential refresh, rate limiting and account state updates on the
// same privacy policy as the inbound request, including pool attempts.
func geminiForwardContext(ctx context.Context, c *gin.Context) context.Context {
	if PrivacyProtectedContext(ctx) {
		if c != nil && !IsPrivacyProtected(c) {
			c.Set(string(ctxkey.PrivacyProtected), true)
		}
		return ctx
	}
	if !IsPrivacyProtected(c) {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return WithPrivacyProtection(ctx)
}

// Upstream data is used for routing inside the attempt. Never return the raw
// cause to a handler that logs the error or hands it to the failover loop.
func protectGeminiForwardError(c *gin.Context, returned *error) {
	err := *returned
	if err == nil || !IsPrivacyProtected(c) {
		return
	}
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) && failover != nil {
		*returned = protectedGatewayFailover(c, PlatformGemini, failover)
		return
	}
	for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded, httputil.ErrRequestBodyMemoryBudget, ErrUpstreamResponseBodyTooLarge} {
		if errors.Is(err, sentinel) {
			*returned = sentinel
			return
		}
	}
	status := c.GetInt(OpsUpstreamStatusCodeKey)
	if status == 0 && c.Writer != nil {
		status = c.Writer.Status()
	}
	if status >= 400 && status <= 599 {
		*returned = fmt.Errorf("gemini gateway error: %d", status)
		return
	}
	*returned = errors.New("gemini gateway request failed")
}

func logGeminiProjectConfigFailure(c *gin.Context, accountID int64, message string) {
	if IsPrivacyProtected(c) {
		log.Printf("[Gemini] status=400 google_config_error failover=true account=%d", accountID)
		return
	}
	log.Printf("[Gemini] status=400 google_config_error failover=true upstream_message=%q account=%d", message, accountID)
}
