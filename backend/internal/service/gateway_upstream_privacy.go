package service

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
)

// The Ops sink needs the original fields for in-memory rule matching before
// discarding them on protected calls. Do not use these fields for reporting.
func (s *GatewayService) gatewayOpsErrorDetails(body []byte) (message, detail string) {
	message = sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
		if maxBytes <= 0 {
			maxBytes = 2048
		}
		detail = truncateString(string(body), maxBytes)
	}
	return message, detail
}

func gatewayClientErrorMessage(c *gin.Context, message string) string {
	if IsPrivacyProtected(c) {
		return "Upstream request failed"
	}
	return message
}

// Keep errors.Is/As working for cancellation, timeouts and size limits without
// exposing arbitrary upstream text through the error logged by the handler.
type protectedGatewayError struct{ cause error }

func (e protectedGatewayError) Error() string { return "upstream error details withheld" }
func (e protectedGatewayError) Unwrap() error { return e.cause }

func gatewayReportedError(protected bool, err error) error {
	if protected && err != nil {
		return protectedGatewayError{cause: err}
	}
	return err
}

func logGatewayUpstreamFailure(c *gin.Context, account *Account, resp *http.Response, body []byte, reason string) {
	if IsPrivacyProtected(c) {
		logger.LegacyPrintf("service.gateway", "%s: Account=%d Status=%d", reason, account.ID, resp.StatusCode)
		return
	}
	logger.LegacyPrintf("service.gateway", "%s: Account=%d(%s) Status=%d RequestID=%s Body=%s",
		reason, account.ID, account.Name, resp.StatusCode, resp.Header.Get("x-request-id"), truncateString(string(body), 1000))
}

func (s *GatewayService) captureClaudeMimicDebug(c *gin.Context, req *http.Request, body []byte, account *Account, tokenType string, mimicClaudeCode bool) {
	if !s.gatewayContentDebugAllowed() || IsPrivacyProtected(c) {
		return
	}
	if c != nil && tokenType == "oauth" {
		c.Set(claudeMimicDebugInfoKey, newClaudeMimicDebugLine(req, body, account, tokenType, mimicClaudeCode))
	}
	if s.debugClaudeMimicEnabled() {
		logClaudeMimicDebug(req, body, account, tokenType, mimicClaudeCode)
	}
}

func (s *GatewayService) logClaudeMimicOnError(c *gin.Context, resp *http.Response, message string) {
	if !s.gatewayContentDebugAllowed() || c == nil || IsPrivacyProtected(c) || !isClaudeCodeCredentialScopeError(message) {
		return
	}
	if line := claudeMimicDebugLineFromContext(c); strings.TrimSpace(line) != "" {
		logger.LegacyPrintf("service.gateway", "[ClaudeMimicDebugOnError] status=%d request_id=%s %s",
			resp.StatusCode, resp.Header.Get("x-request-id"), line)
	}
}
