package service

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/gin-gonic/gin"
)

// Retry callbacks and credit handling only receive a context. Keep the
// request's privacy marker even when a caller supplied a separate context.
func antigravityRequestContext(ctx context.Context, c *gin.Context) context.Context {
	if !PrivacyProtectedContext(ctx) && IsPrivacyProtected(c) {
		return WithPrivacyProtection(ctx)
	}
	return ctx
}

func antigravityDiagnosticBody(ctx context.Context, body []byte, maxBytes int) string {
	if PrivacyProtectedContext(ctx) {
		return "[omitted]"
	}
	return truncateForLog(body, maxBytes)
}

// Google can supply the model string in error.details[].metadata.
func antigravityDiagnosticModel(ctx context.Context, model string) string {
	if PrivacyProtectedContext(ctx) {
		return "[omitted]"
	}
	return model
}

// A provider can put arbitrary text in ErrorInfo.metadata.model. Only use
// exact local identifiers as persistent, scheduler or shared cooldown keys.
// Wildcard routing may authorize a request, but not a provider-supplied name.
func antigravityRateLimitModel(ctx context.Context, account *Account, requested, reported string) string {
	if !PrivacyProtectedContext(ctx) || reported == "" {
		return reported
	}
	requestKey := normalizeAntigravityModelName(requested)
	mappedKey := normalizeAntigravityModelName(resolveFinalAntigravityModelKey(ctx, account, requested))
	if reported == mappedKey || reported == requestKey {
		return strings.Clone(reported)
	}
	if !strings.Contains(reported, "*") {
		if _, known := domain.DefaultAntigravityModelMapping[reported]; known {
			return strings.Clone(reported)
		}
		if account != nil {
			for alias, target := range account.GetModelMapping() {
				if reported == normalizeAntigravityModelName(alias) || reported == normalizeAntigravityModelName(target) {
					return strings.Clone(reported)
				}
			}
		}
	}
	return firstNonEmpty(mappedKey, requestKey)
}

// Prompt-too-long fallback is resolved later by the handler. Retain only the
// rule decision, and apply it only if fallback cannot serve this request.
const antigravityPromptRuleKey = "sub2redact.antigravity_prompt_rule"

func antigravityPromptTooLong(c *gin.Context, account *Account, status int, requestID string, body []byte) *PromptTooLongError {
	if !IsPrivacyProtected(c) {
		return &PromptTooLongError{StatusCode: status, RequestID: requestID, Body: body}
	}
	rule := matchProtectedOpenAIRule(getBoundErrorPassthroughService(c), account.Platform, status, body)
	c.Set(antigravityPromptRuleKey, rule)
	return &PromptTooLongError{StatusCode: status}
}
