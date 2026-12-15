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
	"time"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const openAIPrivacyCanary = "PRIVATE_ECHO_71d0fa"

func protectedGatewayTestContext(path string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("sub2redact.protected", true)
	return c, rec
}

func protectedGatewayResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type": {"application/json"},
			"X-Request-Id": {openAIPrivacyCanary},
			"Set-Cookie":   {"access=" + openAIPrivacyCanary},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func requireProtectedGatewayLogs(t *testing.T, sink *inMemoryLogSink) {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, event := range sink.events {
		require.NotContains(t, event.Message, openAIPrivacyCanary)
		require.NotContains(t, fmt.Sprint(event.Fields), openAIPrivacyCanary)
	}
}

func TestProtectedOpenAIErrorLogs(t *testing.T) {
	logs, restore := captureStructuredLog(t)
	defer restore()
	c, rec := protectedGatewayTestContext("/v1/responses")
	c.Request.Header.Set("User-Agent", openAIPrivacyCanary)
	upstream := &httpUpstreamRecorder{resp: protectedGatewayResponse(400,
		`{"error":{"message":"Instructions are required `+openAIPrivacyCanary+`","param":"instructions","type":"invalid_request_error"}}`)}
	s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	s.cfg.Gateway.LogUpstreamErrorBody = true
	s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes = 2048
	_, err := s.Forward(c.Request.Context(), c, rawChatCompletionsTestAccount(), []byte(`{"model":"gpt-5.1-codex","input":"hello"}`))
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	requireProtectedGatewayLogs(t, logs)
	require.NotContains(t, err.Error(), openAIPrivacyCanary)
	require.Contains(t, err.Error(), "400")
	require.NotContains(t, rec.Body.String(), openAIPrivacyCanary)
}

func TestProtectedOpenAIErrorsDropProviderMedia(t *testing.T) {
	for _, path := range []string{"/v1/responses/input_tokens", "/v1/messages/count_tokens", "/v1/chat/completions", "/v1/responses"} {
		t.Run(path, func(t *testing.T) {
			c, rec := protectedGatewayTestContext(path)
			resp := protectedGatewayResponse(400, `{"error":{"message":"`+openAIPrivacyCanary+`","code":"`+openAIPrivacyCanary+`","param":"`+openAIPrivacyCanary+`"}}`)
			resp.Header.Set("Content-Type", "image/jpeg")
			account := rawChatCompletionsTestAccount()
			delete(account.Credentials, "base_url")
			upstream := &httpUpstreamRecorder{resp: resp}
			s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			var err error
			switch path {
			case "/v1/responses/input_tokens":
				err = s.ForwardResponsesInputTokens(c.Request.Context(), c, account, []byte(`{"model":"gpt-5.4","input":"hello"}`))
			case "/v1/messages/count_tokens":
				err = s.ForwardCountTokensAsAnthropic(c.Request.Context(), c, account,
					[]byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}]}`), "gpt-5.3-codex")
			case "/v1/chat/completions":
				_, err = s.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}]}`), "", "")
			case "/v1/responses":
				_, err = s.Forward(c.Request.Context(), c, account, []byte(`{"model":"gpt-5.4","input":"hello"}`))
			}
			require.Error(t, err)
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, "Bearer sk-test", upstream.lastReq.Header.Get("Authorization"))
			require.Equal(t, 400, rec.Code)
			require.NotContains(t, err.Error(), openAIPrivacyCanary)
			require.NotContains(t, rec.Body.String(), openAIPrivacyCanary)
			require.NotContains(t, fmt.Sprint(rec.Header()), openAIPrivacyCanary)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
		})
	}
}

func TestProtectedOpenAIRetryAfterAndStreamFrame(t *testing.T) {
	c, _ := protectedGatewayTestContext("/v1/responses")
	payload := []byte(`{"error":{"headers":{"retry-after-ms":"1250"},"message":"` + openAIPrivacyCanary + `"}}`)
	var err error = &UpstreamFailoverError{
		StatusCode:      429,
		ResponseHeaders: http.Header{"Set-Cookie": {openAIPrivacyCanary}},
		ResponseBody:    payload,
		StreamFailedFrame: &OpenAIStreamFailedFrame{
			Platform: PlatformOpenAI, Payload: payload, Message: openAIPrivacyCanary,
		},
	}
	protectOpenAIForwardError(c, &err)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Nil(t, failover.StreamFailedFrame)
	require.Empty(t, failover.ResponseBody)
	require.Empty(t, failover.ResponseHeaders.Get("Set-Cookie"))
	seconds, ok := UpstreamRateLimitRetryAfterSeconds(failover.StatusCode, failover.ResponseHeaders, failover.ResponseBody, 60)
	require.True(t, ok)
	require.Equal(t, 2, seconds)
}

func TestProtectedOpenAIForwardFailureSemantics(t *testing.T) {
	c, _ := protectedGatewayTestContext("/v1/responses")
	for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded, httputil.ErrRequestBodyMemoryBudget, errOpenAICyberPolicyForwarded} {
		err := fmt.Errorf("%s: %w", openAIPrivacyCanary, sentinel)
		protectOpenAIForwardError(c, &err)
		require.ErrorIs(t, err, sentinel)
		require.NotContains(t, err.Error(), openAIPrivacyCanary)
	}
	var err error = &PluginTransportError{RequestSent: true, Code: openAIPrivacyCanary, Message: openAIPrivacyCanary}
	protectOpenAIForwardError(c, &err)
	var pluginErr *PluginTransportError
	require.ErrorAs(t, err, &pluginErr)
	require.True(t, pluginErr.RequestSent)
	require.NotContains(t, err.Error(), openAIPrivacyCanary)
}

func TestProtectedOpenAIFailoverRuleExhaustion(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			c, _ := protectedGatewayTestContext("/v1/responses")
			rules := &ErrorPassthroughService{}
			rule := newNonFailoverPassthroughRule(429, "quota keyword", 422, "custom "+openAIPrivacyCanary)
			rule.SkipMonitoring = true
			rule.PassthroughBody = true
			rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
			BindErrorPassthroughService(c, rules)
			message := "quota keyword " + openAIPrivacyCanary
			upstream := &UpstreamFailoverError{StatusCode: 429}
			if stream {
				upstream.StreamFailedFrame = &OpenAIStreamFailedFrame{
					Platform: PlatformOpenAI,
					Payload:  []byte(`{"type":"response.failed","response":{"error":{"type":"rate_limit_error","message":"` + message + `"}}}`),
					Message:  message,
				}
			} else {
				upstream.ResponseBody = []byte(`{"error":{"message":"` + message + `"}}`)
			}
			var err error = upstream
			protectOpenAIForwardError(c, &err)
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, 429, failover.StatusCode)
			require.Empty(t, failover.ResponseBody)
			require.Nil(t, failover.StreamFailedFrame)
			require.NotContains(t, fmt.Sprintf("%#v", failover.protectedRule), openAIPrivacyCanary)
			require.False(t, c.GetBool(OpsSkipPassthroughKey), "a recovered attempt must not skip monitoring")
			// A later attempt must not inherit an earlier attempt's decision.
			miss := protectedOpenAIFailover(c, &UpstreamFailoverError{StatusCode: 429, ResponseBody: []byte(`{"error":{}}`)})
			_, matched := miss.ApplyProtectedOpenAIHTTPRule(c, rules)
			require.False(t, matched)
			require.False(t, c.GetBool(OpsSkipPassthroughKey))
			if stream {
				status, kind, text, ok := ApplyOpenAIStreamFailedFrameRule(c, failover)
				require.True(t, ok)
				require.Equal(t, 422, status)
				require.Equal(t, "upstream_error", kind)
				require.Equal(t, "Upstream request failed", text)
			} else {
				status, ok := failover.ApplyProtectedOpenAIHTTPRule(c, rules)
				require.True(t, ok)
				require.Equal(t, 422, status)
			}
			require.True(t, c.GetBool(OpsSkipPassthroughKey))
		})
	}
}

func TestProtectedOpenAIChatFallbackLogs(t *testing.T) {
	logs, restore := captureStructuredLog(t)
	defer restore()
	c, rec := protectedGatewayTestContext("/v1/chat/completions")
	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		protectedGatewayResponse(404, `{"error":{"message":"not found `+openAIPrivacyCanary+`"}}`),
		protectedGatewayResponse(200, `{"id":"chatcmpl_1","object":"chat.completion","model":"glm-4.5-air","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`),
	}}
	s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	result, err := s.ForwardAsChatCompletions(c.Request.Context(), c, rawChatCompletionsTestAccount(),
		[]byte(`{"model":"glm-4.5-air","messages":[{"role":"user","content":"hello"}]}`), "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 2)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, result.Usage.InputTokens)
	require.Equal(t, 2, result.Usage.OutputTokens)
	requireProtectedGatewayLogs(t, logs)
}

func TestProtectedOpenAIFailover(t *testing.T) {
	c, rec := protectedGatewayTestContext("/v1/messages")
	upstream := &httpUpstreamRecorder{resp: protectedGatewayResponse(400,
		`{"error":{"message":"Our servers are currently overloaded. `+openAIPrivacyCanary+`","headers":{"retry-after-ms":"1250"}}}`)}
	s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	_, err := s.ForwardAsAnthropic(c.Request.Context(), c, rawChatCompletionsTestAccount(),
		[]byte(`{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`), "", "")
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Empty(t, rec.Body.String())
	require.Equal(t, 400, failover.StatusCode)
	require.Equal(t, 503, failover.ClientStatusCode)
	require.True(t, failover.IsOpenAICapacityShed())
	require.True(t, failover.RetryableOnSameAccount)
	require.Equal(t, 1250*time.Millisecond, failover.SameAccountRetryDelay)
	require.NotContains(t, string(failover.ResponseBody), openAIPrivacyCanary)
	require.NotContains(t, failover.ClientMessage, openAIPrivacyCanary)
	require.NotContains(t, fmt.Sprint(failover.ResponseHeaders), openAIPrivacyCanary)
}

func TestProtectedOpenAITransportError(t *testing.T) {
	logs, restore := captureStructuredLog(t)
	defer restore()
	c, _ := protectedGatewayTestContext("/v1/responses")
	repo := &openaiTransportAccountRepoStub{}
	s := &OpenAIGatewayService{accountRepo: repo}
	account := rawChatCompletionsTestAccount()
	err := s.handleOpenAIUpstreamTransportError(c.Request.Context(), c, account, errors.New("proxy authentication required "+openAIPrivacyCanary), false)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, 502, failover.StatusCode)
	require.Len(t, repo.tempUnschedCalls, 1)
	require.NotContains(t, repo.tempUnschedCalls[0].reason, openAIPrivacyCanary)
	requireProtectedGatewayLogs(t, logs)
	err = s.handleOpenAIUpstreamTransportError(c.Request.Context(), c, account, fmt.Errorf("%s: %w", openAIPrivacyCanary, context.Canceled), false)
	require.ErrorIs(t, err, context.Canceled)
	require.NotContains(t, err.Error(), openAIPrivacyCanary)
}

func TestProtectedOpenAICyberUsage(t *testing.T) {
	c, _ := protectedGatewayTestContext("/v1/responses")
	require.True(t, markOpenAICyberPolicyEvent(c,
		[]byte(`{"error":{"code":"cyber_policy","message":"`+openAIPrivacyCanary+`"}}`), 200,
		&OpenAIUsage{InputTokens: 11, OutputTokens: 4}))
	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark)
	require.Equal(t, "cyber_policy", mark.Code)
	require.Equal(t, 200, mark.UpstreamStatus)
	require.Equal(t, 11, mark.UpstreamInTok)
	require.Equal(t, 4, mark.UpstreamOutTok)
	data, err := json.Marshal(mark)
	require.NoError(t, err)
	require.NotContains(t, string(data), openAIPrivacyCanary)
}

func TestProtectedOpenAIReasoningCache(t *testing.T) {
	for _, tc := range []struct {
		name      string
		protected bool
		store     bool
	}{
		{"protected", true, true},
		{"store_false", false, false},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", tc.name, stream), func(t *testing.T) {
				c, rec := protectedGatewayTestContext("/v1/responses")
				c.Set("sub2redact.protected", tc.protected)
				body := []byte(fmt.Sprintf(`{"model":"deepseek-reasoner","store":%t,"stream":%t,"input":[
					{"type":"reasoning","id":"plaintext_only","summary":[{"type":"summary_text","text":"plaintext only"}]},
					{"type":"function_call","call_id":"call_plain","name":"get_value","arguments":"{}"},
					{"type":"function_call_output","call_id":"call_plain","output":"ok"},
					{"type":"reasoning","id":"current","encrypted_content":"opaque_current","summary":[{"type":"summary_text","text":"current summary"}]},
					{"type":"function_call","call_id":"call_0","name":"get_value","arguments":"{}"},
					{"type":"function_call_output","call_id":"call_0","output":"ok"},
					{"type":"reasoning","id":"enc","summary":[],"encrypted_content":"opaque"},
					{"type":"function_call","call_id":"call_1","name":"get_value","arguments":"{}"},
					{"type":"function_call_output","call_id":"call_1","output":"ok"},
					{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}
				]}`, tc.store, stream))
				resp := protectedGatewayResponse(200, `{"id":"chatcmpl_1","object":"chat.completion","model":"deepseek-reasoner","choices":[{"index":0,"message":{"role":"assistant","reasoning_content":"new summary","content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7}}`)
				if stream {
					resp.Header.Set("Content-Type", "text/event-stream")
					resp.Body = io.NopCloser(strings.NewReader(strings.Join([]string{
						`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"new summary"}}]}`,
						`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`,
						`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7}}`,
						"data: [DONE]", "",
					}, "\n\n")))
				}
				upstream := &httpUpstreamRecorder{resp: resp}
				cache := &reasoningRecordingCache{getResp: map[string]string{"enc": openAIPrivacyCanary}}
				s := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream, cache: cache}
				result, err := s.Forward(c.Request.Context(), c, forceChatResponsesFallbackAccount(), body)
				require.NoError(t, err)
				require.Equal(t, 4, result.Usage.InputTokens)
				require.Equal(t, 3, result.Usage.OutputTokens)
				require.Contains(t, rec.Body.String(), "answer")
				require.Contains(t, string(upstream.lastBody), "current summary")
				// Existing stateless API-key replay removes reasoning without encrypted_content.
				require.Equal(t, tc.store, strings.Contains(string(upstream.lastBody), "plaintext only"))
				require.NotContains(t, string(upstream.lastBody), openAIPrivacyCanary)
				require.Empty(t, cache.snapshotSets())
				converted, err := s.convertResponsesShapedChatBody(c, body)
				require.NoError(t, err)
				require.Contains(t, string(converted), "current summary")
				require.NotContains(t, string(converted), openAIPrivacyCanary)
			})
		}
	}
}
