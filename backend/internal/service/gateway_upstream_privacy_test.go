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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const gatewayPrivacyMarker = "synthetic-anthropic-error-echo-28279"

func captureGatewayPrivacyLogs(t *testing.T) {
	t.Helper()
	sink, stop := captureStructuredLog(t)
	t.Cleanup(stop)
	t.Cleanup(func() {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		for _, e := range sink.events {
			require.NotContains(t, e.Message, gatewayPrivacyMarker)
			require.NotContains(t, fmt.Sprint(e.Fields), gatewayPrivacyMarker)
		}
	})
}

func TestGatewayAnthropicPrivacyUpstreamErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	captureGatewayPrivacyLogs(t)
	const rejection = `{"type":"error","error":{"type":"invalid_request_error","message":"` + gatewayPrivacyMarker + `"}}`
	const unsupported = `{"error":{"message":"Not found: /v1/messages/count_tokens ` + gatewayPrivacyMarker + `"}}`
	const overload = "event: error\ndata: " + `{"type":"error","error":{"type":"overloaded_error","message":"` + gatewayPrivacyMarker + `"}}` + "\n\n"
	const count = "/v1/messages/count_tokens"
	const messages = "/v1/messages"
	const chat = "/v1/chat/completions"
	const responses = "/v1/responses"
	for _, tc := range []struct {
		name, path          string
		upstreamStatus      int
		upstreamBody        string
		passthrough, stream bool
		clientStatus        int
		failover            int
	}{
		{"messages", messages, 400, rejection, false, false, 400, 0},
		{"passthrough", messages, 400, rejection, true, false, 400, 0},
		{"count", count, 422, rejection, false, false, 422, 0},
		{"count_passthrough", count, 422, rejection, true, false, 422, 0},
		{"count_fallback", count, 404, unsupported, true, false, 404, 0},
		{"chat", chat, 422, rejection, false, false, 422, 0},
		{"responses", responses, 422, rejection, false, false, 422, 0},
		{"chat_buffered", chat, 200, anthropicStreamWithInBandError(gatewayPrivacyMarker, ""), false, false, 502, 0},
		{"responses_buffered", responses, 200, anthropicStreamWithInBandError(gatewayPrivacyMarker, ""), false, false, 502, 0},
		{"chat_stream", chat, 200, anthropicStreamWithInBandError(gatewayPrivacyMarker, ""), false, true, 200, 403},
		{"responses_stream", responses, 200, anthropicStreamWithInBandError(gatewayPrivacyMarker, ""), false, true, 200, 403},
		{"messages_overload", messages, 200, overload, false, true, 200, 529},
		{"chat_overload", chat, 200, overload, false, true, 200, 529},
		{"responses_overload", responses, 200, overload, false, true, 200, 529},
		{"passthrough_failover", messages, 529, rejection, true, false, 200, 529},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := `"messages":[{"role":"user","content":"hi"}]`
			if tc.path == responses {
				input = `"input":"hi"`
			}
			body := []byte(fmt.Sprintf(`{"model":"claude-sonnet-4-6",%s,"stream":%t}`, input, tc.stream))
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
			c.Set("sub2redact.protected", true)
			upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
				StatusCode: tc.upstreamStatus,
				Header:     http.Header{"X-Request-Id": []string{gatewayPrivacyMarker}},
				Body:       io.NopCloser(strings.NewReader(tc.upstreamBody)),
			}}
			cfg := &config.Config{Gateway: config.GatewayConfig{LogUpstreamErrorBody: true, LogUpstreamErrorBodyMaxBytes: 1024}}
			repo := &gatewayForwardErrorPolicyRepoStub{}
			svc := &GatewayService{
				cfg: cfg, httpUpstream: upstream,
				rateLimitService:     NewRateLimitService(repo, nil, cfg, nil, nil),
				tlsFPProfileService:  &TLSFingerprintProfileService{},
				deferredService:      &DeferredService{},
				responseHeaderFilter: compileResponseHeaderFilter(cfg),
			}
			account := newAnthropicAPIKeyAccountForTest()
			account.Extra["anthropic_passthrough"] = tc.passthrough
			if tc.path == messages && !tc.passthrough {
				account = newAnthropicOAuthAccountForPartialUsageTest()
			}
			ctx := c.Request.Context()
			var result *ForwardResult
			var err error
			switch tc.path {
			case chat:
				result, err = svc.ForwardAsChatCompletions(ctx, c, account, body, nil)
			case responses:
				result, err = svc.ForwardAsResponses(ctx, c, account, body, nil)
			default:
				parsed, parseErr := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
				require.NoError(t, parseErr)
				if tc.path == count {
					err = svc.ForwardCountTokens(ctx, c, account, parsed)
				} else {
					result, err = svc.Forward(ctx, c, account, parsed)
				}
			}
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, tc.clientStatus, rec.Code)
			require.NotContains(t, rec.Body.String(), gatewayPrivacyMarker)
			if tc.upstreamBody == unsupported {
				require.NoError(t, err)
				require.Contains(t, rec.Body.String(), "not_found_error")
				return
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), gatewayPrivacyMarker)
			if tc.failover != 0 {
				var failure *UpstreamFailoverError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, tc.failover, failure.StatusCode)
				require.Nil(t, result)
				if tc.failover == 529 {
					require.Equal(t, 1, repo.overloadCalls)
				}
			} else if tc.upstreamStatus == 200 {
				require.NotNil(t, result)
				require.EqualValues(t, 20, result.Usage.InputTokens)
			}
			for _, key := range []string{OpsUpstreamErrorMessageKey, OpsUpstreamErrorDetailKey, OpsUpstreamErrorsKey} {
				value, _ := c.Get(key)
				data, marshalErr := json.Marshal(value)
				require.NoError(t, marshalErr)
				require.NotContains(t, string(data), gatewayPrivacyMarker)
			}
		})
	}
}

func TestGatewayPrivacyFailoverDecision(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	rule := newNonFailoverPassthroughRule(503, gatewayPrivacyMarker, 418, gatewayPrivacyMarker)
	rule.Platforms = []string{PlatformGemini}
	rule.PassthroughBody = true
	rule.SkipMonitoring = true
	rules := &ErrorPassthroughService{}
	rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
	BindErrorPassthroughService(c, rules)
	raw := &UpstreamFailoverError{StatusCode: 503, ResponseBody: []byte(gatewayPrivacyMarker),
		ResponseHeaders: http.Header{"X-Request-Id": []string{gatewayPrivacyMarker}}, ClientMessage: gatewayPrivacyMarker,
		RetryableOnSameAccount: true, ForceCacheBilling: true}
	require.Same(t, raw, protectedGatewayFailover(c, PlatformGemini, raw))
	c.Set("sub2redact.protected", true)
	safe := protectedGatewayFailover(c, PlatformGemini, raw)
	require.Empty(t, safe.ResponseBody)
	require.Empty(t, safe.ResponseHeaders)
	require.NotContains(t, safe.ClientMessage, gatewayPrivacyMarker)
	require.NotEmpty(t, raw.ResponseBody)
	require.True(t, safe.RetryableOnSameAccount)
	require.True(t, safe.ForceCacheBilling)
	require.False(t, c.GetBool(OpsSkipPassthroughKey))
	miss := protectedGatewayFailover(c, PlatformAnthropic, raw)
	_, ok := miss.ApplyProtectedGatewayRule(c, rules, PlatformAnthropic)
	require.False(t, ok)
	status, matched := safe.ApplyProtectedGatewayRule(c, nil, PlatformGemini)
	require.True(t, matched)
	require.Equal(t, 418, status)
	require.True(t, c.GetBool(OpsSkipPassthroughKey))
	raw.StatusCode = http.StatusTooManyRequests
	raw.ResponseHeaders.Set("Retry-After-Ms", "1500")
	safe = protectedGatewayFailover(c, PlatformGemini, raw)
	require.Equal(t, http.Header{"Retry-After": {"1.5"}}, safe.ResponseHeaders)
	raw.ResponseHeaders.Set("Retry-After-Ms", gatewayPrivacyMarker)
	safe = protectedGatewayFailover(c, PlatformGemini, raw)
	require.Empty(t, safe.ResponseHeaders)
}

func TestGatewayAnthropicPrivacyPassthroughRule(t *testing.T) {
	captureGatewayPrivacyLogs(t)
	for _, exhausted := range []bool{false, true} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Set("sub2redact.protected", true)
		rule := newNonFailoverPassthroughRule(422, gatewayPrivacyMarker, 418, "")
		rule.PassthroughBody = true
		rule.SkipMonitoring = true
		rules := &ErrorPassthroughService{}
		rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
		BindErrorPassthroughService(c, rules)
		resp := &http.Response{StatusCode: 422, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"` + gatewayPrivacyMarker + `"}}`))}
		svc := &GatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{LogUpstreamErrorBody: true}}}
		handle := svc.handleErrorResponse
		if exhausted {
			handle = svc.handleRetryExhaustedError
		}
		_, err := handle(context.Background(), resp, c, newAnthropicAPIKeyAccountForTest())
		require.Error(t, err)
		require.Equal(t, 418, rec.Code, "rule matching should still see the source body")
		events := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
		require.Len(t, events, 1)
		require.True(t, events[0].SkipMonitoring, "the attempt should keep its classification")
		require.Empty(t, events[0].Message)
		require.Empty(t, events[0].Detail)
		require.NotContains(t, rec.Body.String(), gatewayPrivacyMarker)
		require.NotContains(t, err.Error(), gatewayPrivacyMarker)
	}
}

func TestGatewayAnthropicPrivacyTransport(t *testing.T) {
	captureGatewayPrivacyLogs(t)
	c := newTransportErrorTestGin(t)
	c.Set("sub2redact.protected", true)
	repo := &transportTempUnschedRepoStub{}
	svc := &GatewayService{accountRepo: repo}
	account := newAnthropicAPIKeyAccountForTest()
	ctx := context.Background()
	err := svc.handleUpstreamTransportError(ctx, c, account, errors.New(gatewayPrivacyMarker+": connect: connection refused"), OpsUpstreamErrorEvent{})
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, 1, repo.calls)
	require.NotContains(t, repo.lastReason, gatewayPrivacyMarker)
	err = svc.handleUpstreamTransportError(ctx, c, account, fmt.Errorf("%s: %w", gatewayPrivacyMarker, context.Canceled), OpsUpstreamErrorEvent{})
	require.ErrorIs(t, err, context.Canceled)
	require.NotContains(t, err.Error(), gatewayPrivacyMarker)
}

func TestGatewayAnthropicPrivacyDebugDisabled(t *testing.T) {
	captureGatewayPrivacyLogs(t)
	path := filepath.Join(t.TempDir(), "gateway.log")
	t.Setenv(debugGatewayBodyEnv, path)
	t.Setenv("SUB2API_DEBUG_CLAUDE_MIMIC", "true")
	cfg := &config.Config{Gateway: config.GatewayConfig{ChatPrivacyPilot: true}}
	svc := NewGatewayService(nil, nil, nil, nil, nil, nil, nil, nil, cfg,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	require.False(t, svc.debugClaudeMimicEnabled())
	require.Nil(t, svc.debugGatewayBodyFile.Load())
	require.NoFileExists(t, path)
	// Even an already-open debug output and a pre-existing OAuth fingerprint
	// must be inert when privacy is enabled.
	file, err := os.Create(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	svc.debugGatewayBodyFile.Store(file)
	svc.debugClaudeMimic.Store(true)
	svc.debugLogGatewaySnapshot("CLIENT_ORIGINAL", nil, []byte(gatewayPrivacyMarker), nil)
	info, err := file.Stat()
	require.NoError(t, err)
	require.Zero(t, info.Size())
	c := newTransportErrorTestGin(t)
	svc.captureClaudeMimicDebug(c, c.Request, []byte(gatewayPrivacyMarker), newAnthropicOAuthAccountForPartialUsageTest(), "oauth", true)
	_, exists := c.Get(claudeMimicDebugInfoKey)
	require.False(t, exists)
	c.Set(claudeMimicDebugInfoKey, gatewayPrivacyMarker)
	svc.logClaudeMimicOnError(c, &http.Response{}, "Only authorized for use with Claude Code and cannot be used for other API requests")
}
