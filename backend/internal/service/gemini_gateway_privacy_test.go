//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const geminiPrivacyCanary = "GEMINI_PRIVATE_ECHO_c2c83a"

func newProtectedGeminiContext(path string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("sub2redact.protected", true)
	return c, rec
}

func protectedGeminiService(status int, body string) (*GeminiMessagesCompatService, *geminiCompatHTTPUpstreamStub) {
	upstream := &geminiCompatHTTPUpstreamStub{response: &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type":      {"application/json"},
			"X-Goog-Request-Id": {geminiPrivacyCanary},
			"X-Request-Id":      {geminiPrivacyCanary},
			"Set-Cookie":        {geminiPrivacyCanary},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}}
	cfg := &config.Config{}
	cfg.Gateway.LogUpstreamErrorBody = true
	cfg.Gateway.LogUpstreamErrorBodyMaxBytes = 2048
	return &GeminiMessagesCompatService{cfg: cfg, httpUpstream: upstream}, upstream
}

func requireProtectedGeminiLogs(t *testing.T, sink *inMemoryLogSink) {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, event := range sink.events {
		require.NotContains(t, event.Message, geminiPrivacyCanary)
		require.NotContains(t, fmt.Sprint(event.Fields), geminiPrivacyCanary)
	}
}

func TestProtectedGeminiMappedErrors(t *testing.T) {
	logs, restore := captureStructuredLog(t)
	defer restore()
	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1/responses", "/v1beta/models/gemini-2.5-flash:generateContent"} {
		t.Run(path, func(t *testing.T) {
			c, rec := newProtectedGeminiContext(path)
			s, upstream := protectedGeminiService(400, `{"error":{"status":"INVALID_ARGUMENT","code":400,"message":"`+geminiPrivacyCanary+`"}}`)
			upstream.response.Header.Set("Content-Type", "image/jpeg")
			account := geminiPoolModeAPIKeyAccount()
			var err error
			switch path {
			case "/v1/messages":
				_, err = s.Forward(c.Request.Context(), c, account,
					[]byte(`{"model":"gemini-2.5-flash","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
			case "/v1/chat/completions":
				_, err = s.ForwardAsChatCompletions(c.Request.Context(), c, account,
					[]byte(`{"model":"gemini-2.5-flash","messages":[{"role":"user","content":"hi"}]}`))
			case "/v1/responses":
				_, err = s.ForwardAsResponses(c.Request.Context(), c, account,
					[]byte(`{"model":"gemini-2.5-flash","input":"hi"}`))
			default:
				_, err = s.ForwardNative(c.Request.Context(), c, account, "gemini-2.5-flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
			}
			require.Error(t, err)
			require.Equal(t, 1, upstream.calls)
			require.Equal(t, 400, rec.Code)
			require.Contains(t, err.Error(), "400")
			require.NotContains(t, err.Error(), geminiPrivacyCanary)
			require.Nil(t, errors.Unwrap(err))
			require.NotContains(t, rec.Body.String(), geminiPrivacyCanary)
			require.NotContains(t, fmt.Sprint(rec.Header()), geminiPrivacyCanary)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.Equal(t, 400, c.GetInt(OpsUpstreamStatusCodeKey))
			require.Empty(t, c.GetString(OpsUpstreamErrorMessageKey))
			require.Empty(t, c.GetString(OpsUpstreamErrorDetailKey))
		})
	}
	requireProtectedGeminiLogs(t, logs)
}

func TestProtectedGeminiProjectConfigRetry(t *testing.T) {
	logs, restore := captureStructuredLog(t)
	defer restore()
	c, rec := newProtectedGeminiContext("/v1/messages")
	rules := &ErrorPassthroughService{}
	rule := newNonFailoverPassthroughRule(400, "invalid project resource name", 422, geminiPrivacyCanary)
	rule.Platforms = []string{PlatformGemini}
	rule.SkipMonitoring = true
	rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
	BindErrorPassthroughService(c, rules)
	s, upstream := protectedGeminiService(400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"Invalid project resource name `+geminiPrivacyCanary+`"}}`)
	_, err := s.Forward(c.Request.Context(), c, geminiPoolModeAPIKeyAccount(),
		[]byte(`{"model":"gemini-2.5-flash","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, 1, upstream.calls)
	require.Equal(t, 400, failover.StatusCode)
	require.True(t, failover.RetryableOnSameAccount)
	require.True(t, failover.ShouldRetryNextAccount())
	require.Empty(t, failover.ResponseBody)
	require.Empty(t, failover.ResponseHeaders)
	require.Empty(t, rec.Body.String())
	require.False(t, c.GetBool(OpsSkipPassthroughKey))
	status, matched := failover.ApplyProtectedGatewayRule(c, rules, PlatformGemini)
	require.True(t, matched)
	require.Equal(t, 422, status)
	require.True(t, c.GetBool(OpsSkipPassthroughKey))
	requireProtectedGeminiLogs(t, logs)
}

func TestProtectedGeminiPassthroughAndCustomRules(t *testing.T) {
	body := []byte(`{"error":{"code":422,"message":"bad schema ` + geminiPrivacyCanary + `"}}`)
	s, _ := protectedGeminiService(422, string(body))
	for _, format := range []string{"messages", "chat", "responses", "skipped"} {
		t.Run(format, func(t *testing.T) {
			c, rec := newProtectedGeminiContext("/v1/messages")
			account := geminiPoolModeAPIKeyAccount()
			rule := newNonFailoverPassthroughRule(422, "bad schema", 418, geminiPrivacyCanary)
			rule.PassthroughBody = true
			rule.SkipMonitoring = true
			rules := &ErrorPassthroughService{}
			rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
			BindErrorPassthroughService(c, rules)
			var err error
			switch format {
			case "messages":
				err = s.writeGeminiMappedError(c, account, 422, geminiPrivacyCanary, body)
			case "skipped":
				err = s.writeGeminiCustomCodeSkippedError(c, account, 422, geminiPrivacyCanary, body, func() {
					_ = s.writeClaudeError(c, 500, "api_error", geminiCustomCodeSkippedClientMessage)
				})
			default:
				protocol := geminiOpenAIProtocolChatCompletions
				if format == "responses" {
					protocol = geminiOpenAIProtocolResponses
				}
				err = s.writeGeminiOpenAIMappedError(c, protocol, account, 422, geminiPrivacyCanary, body)
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), geminiPrivacyCanary)
			require.NotContains(t, rec.Body.String(), geminiPrivacyCanary)
			if format == "skipped" {
				require.Equal(t, 500, rec.Code)
			} else {
				require.Equal(t, 418, rec.Code)
				require.True(t, c.GetBool(OpsSkipPassthroughKey))
			}
		})
	}
}

func TestProtectedGeminiTransportAndCredentials(t *testing.T) {
	logs, restore := captureStructuredLog(t)
	defer restore()
	c, _ := newProtectedGeminiContext("/v1/messages")
	s, _, repo := newGeminiTransportErrorService(errors.New("proxy authentication required: " + geminiPrivacyCanary))
	account := geminiPoolModeAPIKeyAccount()
	_, err := s.Forward(c.Request.Context(), c, account, []byte(`{"model":"gemini-2.5-flash","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, 502, failover.StatusCode)
	require.Equal(t, 1, repo.calls)
	require.NotContains(t, repo.lastReason, geminiPrivacyCanary)
	err = s.handleUpstreamTransportError(c.Request.Context(), c, account, fmt.Errorf("%s: %w", geminiPrivacyCanary, context.Canceled))
	require.ErrorIs(t, err, context.Canceled)
	require.NotContains(t, err.Error(), geminiPrivacyCanary)
	authRepo := &errorPolicyRepoStub{}
	s.accountRepo = authRepo
	rejected := s.handleVertexServiceAccountNotFound(c.Request.Context(), c, account, &vertexTokenRequestError{
		StatusCode: 400, Code: "invalid_grant", Description: "account not found " + geminiPrivacyCanary,
	})
	require.NotNil(t, rejected)
	require.Equal(t, 401, rejected.StatusCode)
	require.Equal(t, 1, authRepo.setErrCalls)
	require.NotContains(t, authRepo.lastErrorMsg, geminiPrivacyCanary)
	requireProtectedGeminiLogs(t, logs)
}

func TestProtectedGeminiSignalAndAttemptContext(t *testing.T) {
	c, _ := newProtectedGeminiContext("/v1/messages")
	require.True(t, PrivacyProtectedContext(geminiForwardContext(c.Request.Context(), c)))
	c.Set("sub2redact.protected", false)
	geminiForwardContext(WithPrivacyProtection(c.Request.Context()), c)
	require.True(t, IsPrivacyProtected(c))
	s, _ := protectedGeminiService(200, "")
	s.markGeminiResponseSignal(c, geminiPoolModeAPIKeyAccount(), geminiResponseSignal{
		Kind: geminiSignalError, Status: 429, Reason: geminiPrivacyCanary,
		Message: geminiPrivacyCanary, Detail: geminiPrivacyCanary,
	}, true, geminiPrivacyCanary)
	signal, ok := GetOpsStreamError(c)
	require.True(t, ok)
	require.Equal(t, 429, signal.IntendedStatus)
	require.True(t, signal.CountTowardsSLA)
	require.NotContains(t, fmt.Sprintf("%+v", signal), geminiPrivacyCanary)
}

func TestProtectedGeminiResponsesSkipsHistoryAndKeepsUsage(t *testing.T) {
	c, rec := newProtectedGeminiContext("/v1/responses")
	s, upstream := protectedGeminiService(200, `{"candidates":[{"content":{"parts":[{"text":"hello"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15}}`)
	cache := &geminiResponsesStateMemoryCache{}
	s.cache = cache
	result, err := s.ForwardAsResponses(c.Request.Context(), c, geminiPoolModeAPIKeyAccount(), []byte(`{"model":"gemini-2.5-flash","store":true,"input":"hi"}`))
	require.NoError(t, err)
	require.Equal(t, 1, upstream.calls)
	require.Equal(t, 10, result.Usage.InputTokens)
	require.Equal(t, 5, result.Usage.OutputTokens)
	require.Contains(t, rec.Body.String(), "hello")
	s.saveGeminiResponsesState(c.Request.Context(), c, "resp_private", []json.RawMessage{json.RawMessage(`{"type":"message"}`)}, nil)
	require.Zero(t, cache.setCalls)
	c, rec = newProtectedGeminiContext("/v1/responses")
	_, err = s.ForwardAsResponses(c.Request.Context(), c, geminiPoolModeAPIKeyAccount(),
		[]byte(`{"model":"gemini-2.5-flash","previous_response_id":"`+geminiPrivacyCanary+`","input":"continue"}`))
	require.Error(t, err)
	require.Equal(t, 400, rec.Code)
	require.NotContains(t, err.Error(), geminiPrivacyCanary)
	require.NotContains(t, rec.Body.String(), geminiPrivacyCanary)
	require.Zero(t, cache.getCalls)
	require.Equal(t, 1, upstream.calls)
}
