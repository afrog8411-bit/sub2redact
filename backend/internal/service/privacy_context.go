package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
)

// WithPrivacyProtection propagates the gateway's no-body logging policy.
func WithPrivacyProtection(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxkey.PrivacyProtected, true)
}

func PrivacyProtectedContext(ctx context.Context) bool {
	return ctx != nil && ctx.Value(ctxkey.PrivacyProtected) == true
}

func IsPrivacyProtected(c *gin.Context) bool {
	return c != nil && (c.GetBool(string(ctxkey.PrivacyProtected)) || (c.Request != nil && PrivacyProtectedContext(c.Request.Context())))
}
