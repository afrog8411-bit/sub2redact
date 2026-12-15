package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// Keep raw provider errors inside the attempt. They are needed to classify
// retries, but can echo prompts, credentials, or non-text response bodies.
func openAIUpstreamLogField(c *gin.Context, field zap.Field) zap.Field {
	if IsPrivacyProtected(c) {
		return zap.Skip()
	}
	return field
}

func openAIUpstreamLogValue(c *gin.Context, value string) string {
	if IsPrivacyProtected(c) {
		return ""
	}
	return value
}

var errProtectedOpenAIUpstream = errors.New("upstream request failed")

func openAIUpstreamLogError(c *gin.Context, err error) error {
	if err != nil && IsPrivacyProtected(c) {
		return errProtectedOpenAIUpstream
	}
	return err
}

// The handler logs errors and passes failover values to the health breaker.
// Return a new value without a reference to the original cause or payload.
// The status, timing, retry decisions, billing flags and typed failure reasons
// have already been determined by the gateway at this point.
func protectOpenAIForwardError(c *gin.Context, returned *error) {
	err := *returned
	if err == nil || !IsPrivacyProtected(c) {
		return
	}
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) && failover != nil {
		*returned = protectedOpenAIFailover(c, failover)
		return
	}
	var pluginErr *PluginTransportError
	if errors.As(err, &pluginErr) && pluginErr != nil {
		*returned = &PluginTransportError{RequestSent: pluginErr.RequestSent, Message: "Upstream request failed"}
		return
	}
	if code, message, ok := OpenAIUpstreamStreamReadErrorDetails(err); ok {
		*returned = &openAIUpstreamStreamReadError{cause: errProtectedOpenAIUpstream, clientCode: code, clientMessage: message}
		return
	}
	for _, sentinel := range []error{
		context.Canceled, context.DeadlineExceeded, httputil.ErrRequestBodyMemoryBudget,
		ErrUpstreamResponseBodyTooLarge, ErrOpenAIUpstreamStreamTruncated, errOpenAICyberPolicyForwarded,
	} {
		if errors.Is(err, sentinel) {
			*returned = sentinel
			return
		}
	}
	// The handler uses these prefixes to avoid appending a second error frame
	// after the gateway already delivered the terminal event.
	for _, prefix := range []string{"upstream response failed:", "non-streaming openai protocol error:"} {
		if strings.HasPrefix(err.Error(), prefix) {
			*returned = errors.New(prefix + " upstream request failed")
			return
		}
	}
	status := c.GetInt(OpsUpstreamStatusCodeKey)
	if status == 0 && c.Writer != nil {
		status = c.Writer.Status()
	}
	if status >= 400 && status <= 599 {
		*returned = fmt.Errorf("upstream error: %d", status)
		return
	}
	*returned = errProtectedOpenAIUpstream
}

// Resolve rules while the original payload is available. Only apply the skip
// flag on exhaustion, so a recovered attempt cannot suppress a later failure.
type protectedOpenAIFailoverRules struct {
	http, stream protectedOpenAIRuleDecision
}

type protectedOpenAIRuleDecision struct {
	status         int
	skipMonitoring bool
}

func matchProtectedOpenAIRule(svc *ErrorPassthroughService, platform string, status int, body []byte) protectedOpenAIRuleDecision {
	if svc == nil || status <= 0 || len(body) == 0 {
		return protectedOpenAIRuleDecision{}
	}
	rule := svc.MatchRule(platform, status, body)
	if rule == nil {
		return protectedOpenAIRuleDecision{}
	}
	if !rule.PassthroughCode && rule.ResponseCode != nil {
		status = *rule.ResponseCode
	}
	return protectedOpenAIRuleDecision{status: status, skipMonitoring: rule.SkipMonitoring}
}

func (r protectedOpenAIRuleDecision) apply(c *gin.Context) (int, bool) {
	if r.status <= 0 {
		return 0, false
	}
	if r.skipMonitoring && c != nil {
		c.Set(OpsSkipPassthroughKey, true)
	}
	return r.status, true
}

// ApplyProtectedOpenAIHTTPRule exposes only the status of the selected rule.
// Local errors can enter the handler without going through Forward.
func (e *UpstreamFailoverError) ApplyProtectedOpenAIHTTPRule(c *gin.Context, svc *ErrorPassthroughService) (int, bool) {
	if e.protectedRule != nil {
		return e.protectedRule.http.apply(c)
	}
	return matchProtectedOpenAIRule(svc, PlatformOpenAI, e.StatusCode, e.ResponseBody).apply(c)
}

func protectedOpenAIFailover(c *gin.Context, source *UpstreamFailoverError) *UpstreamFailoverError {
	if source.protectedRule != nil {
		return source
	}
	safe := *source
	svc := getBoundErrorPassthroughService(c)
	safe.protectedRule = &protectedOpenAIFailoverRules{
		http: matchProtectedOpenAIRule(svc, PlatformOpenAI, source.StatusCode, source.ResponseBody),
	}
	if frame := source.StreamFailedFrame; svc != nil && frame != nil {
		status := openAIStreamFailedEventSemanticStatus(frame.Payload, frame.Message)
		body := openAIStreamFailedEventPassthroughBody(frame.Payload, frame.Message)
		safe.protectedRule.stream = matchProtectedOpenAIRule(svc, frame.Platform, status, body)
	}
	safe.ResponseHeaders = nil
	safe.ResponseBody = nil
	safe.StreamFailedFrame = nil
	if source.ClientMessage != "" {
		safe.ClientMessage = "Upstream request failed"
	}

	// Rebuild only the fixed codes needed after exhaustion. Never copy a
	// free-form code, response header or error message from the provider.
	switch {
	case source.IsOpenAICapacityShed():
		safe.ResponseBody = []byte(`{"error":{"code":"server_is_overloaded"}}`)
		safe.ClientMessage = openAICapacityShedClientMessage("", nil)
	case source.IsOpenAIRequestBodyTooLarge():
		safe.ClientMessage = OpenAIRequestBodyTooLargeClientMessage
	case source.Reason == OpenAIUpstreamAccessStateReason:
		safe.ClientMessage = openAIUpstreamAccessUnavailableClientMessage
	case source.StatusCode == http.StatusBadRequest && IsOpenAICompatibleModelNotFound400(source.ResponseBody):
		safe.ResponseBody = []byte(`{"error":{"code":"model_not_found","message":"Model not found"}}`)
	case IsOpenAISilentRefusalErrorBody(source.ResponseBody):
		safe.ResponseBody = openAISilentRefusalErrorBody()
	case source.StatusCode == http.StatusTooManyRequests:
		// Handlers apply the configured Retry-After cap after account retries.
		if delay, ok := parseUpstreamRetryAfterDelay(source.ResponseHeaders, source.ResponseBody); ok && delay > 0 {
			safe.ResponseHeaders = http.Header{"Retry-After": {strconv.FormatFloat(delay.Seconds(), 'f', -1, 64)}}
		}
	}
	return &safe
}
