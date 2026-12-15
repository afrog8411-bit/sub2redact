//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/stretchr/testify/require"
)

const antigravityPrivacyCanary = "synthetic-ag-echo-863025"

func captureAntigravityPrivacyLogs(t *testing.T) *inMemoryLogSink {
	t.Helper()
	sink, stop := captureStructuredLog(t)
	t.Cleanup(stop)
	t.Cleanup(func() {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		for _, event := range sink.events {
			require.NotContains(t, event.Message, antigravityPrivacyCanary)
			require.NotContains(t, fmt.Sprint(event.Fields), antigravityPrivacyCanary)
		}
	})
	return sink
}

func antigravityPrivacyResponse(status int, message string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"X-Request-Id": []string{antigravityPrivacyCanary}},
		Body:       io.NopCloser(strings.NewReader(fmt.Sprintf(`{"error":{"code":%d,"message":%q}}`, status, message+" "+antigravityPrivacyCanary))),
	}
}

func TestAntigravityPrivacyRetry(t *testing.T) {
	setupBare429Test(t)
	sink := captureAntigravityPrivacyLogs(t)
	synctest.Test(t, func(t *testing.T) {
		c := newBare429TestContext()
		c.Set("sub2redact.protected", true)
		upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
			antigravityPrivacyResponse(500, "failed"),
			antigravityPrivacyResponse(429, "busy"),
			antigravityPrivacyResponse(429, "busy"),
		}}
		svc := newAntigravityTestService(&config.Config{Gateway: config.GatewayConfig{LogUpstreamErrorBody: true}})
		repo := &stubAntigravityAccountRepo{}
		svc.accountRepo = repo
		result, err := svc.antigravityRetryLoop(antigravityRetryLoopParams{
			ctx: context.Background(), c: c, account: bare429Account(42), accountRepo: repo,
			httpUpstream: upstream, settingService: svc.settingService, handleError: svc.handleUpstreamError,
			action: "streamGenerateContent", accessToken: "test-token", requestedModel: "claude-sonnet-4-6",
			body: []byte(`{"request":{}}`),
		})
		require.NoError(t, err)
		defer func() { _ = result.resp.Body.Close() }()
		require.Equal(t, http.StatusTooManyRequests, result.resp.StatusCode)
		require.Equal(t, antigravityMaxRetries, upstream.callCount)
		require.Len(t, repo.modelRateLimitCalls, 1)
		require.Equal(t, "claude-sonnet-4-6", repo.modelRateLimitCalls[0].modelKey)
		events, err := json.Marshal(c.MustGet(OpsUpstreamErrorsKey))
		require.NoError(t, err)
		require.NotContains(t, string(events), antigravityPrivacyCanary)
		require.Contains(t, string(events), "retry")
	})
	require.True(t, sink.ContainsMessage("status=500 retry="))
	require.True(t, sink.ContainsMessage("status=429 rate_limited"))
}

func TestAntigravityPrivacyErrors(t *testing.T) {
	setupBare429Test(t)
	captureAntigravityPrivacyLogs(t)
	for _, tc := range []struct {
		path, reason     string
		status           int
		failover, prompt bool
	}{
		{"messages", "Invalid project resource name", 400, true, false},
		{"messages", "Prompt is too long", 400, false, true},
		{"messages", "Invalid request", 400, false, false},
		{"messages", "Rate limited", 429, true, false},
		{"chat/completions", "Prompt is too long", 400, false, false},
		{"responses", "Prompt is too long", 400, false, false},
		{"responses", "Unauthorized", 401, true, false},
		{"gemini", "Invalid project resource name", 400, true, false},
	} {
		t.Run(tc.path+"/"+tc.reason, func(t *testing.T) {
			body := []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}],"max_tokens":100}`)
			if tc.path == "responses" {
				body = []byte(`{"model":"claude-sonnet-4-6","input":"hi"}`)
			}
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/"+tc.path, body)
			c.Set("sub2redact.protected", true)
			c.Request.Header.Set("session_id", antigravityPrivacyCanary)
			upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{antigravityPrivacyResponse(tc.status, tc.reason)}}
			svc := newAntigravityCompatService(config.GatewayConfig{LogUpstreamErrorBody: true, MaxLineSize: defaultMaxLineSize}, upstream)
			if tc.status == 429 {
				upstream.responses[0].Header.Set("Retry-After", "120")
				svc.accountRepo = &stubAntigravityAccountRepo{}
			}
			account := newAntigravityCompatAccount(AccountTypeOAuth)
			rule := newNonFailoverPassthroughRule(tc.status, antigravityPrivacyCanary, http.StatusTeapot, "")
			rule.PassthroughBody, rule.SkipMonitoring = true, true
			platform := account.Platform
			if tc.path == "gemini" {
				platform = PlatformGemini
			}
			rule.Platforms = []string{platform}
			rules := &ErrorPassthroughService{}
			rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
			BindErrorPassthroughService(c, rules)
			var err error
			switch tc.path {
			case "messages":
				_, err = svc.Forward(context.Background(), c, account, body, true)
			case "chat/completions":
				_, err = svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
			case "responses":
				_, err = svc.ForwardAsResponses(context.Background(), c, account, body, nil)
			case "gemini":
				_, err = svc.ForwardGemini(context.Background(), c, account, "gemini-3.1-pro-high", "generateContent", false,
					[]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`), true)
			}
			require.Equal(t, 1, upstream.callCount)
			require.Error(t, err)
			require.NotContains(t, err.Error(), antigravityPrivacyCanary)
			if tc.failover {
				var failover *UpstreamFailoverError
				require.ErrorAs(t, err, &failover)
				require.Equal(t, tc.status, failover.StatusCode)
				require.Empty(t, failover.ResponseBody)
				require.NotContains(t, fmt.Sprint(failover.ResponseHeaders), antigravityPrivacyCanary)
				if tc.status == 429 {
					require.True(t, failover.ForceCacheBilling)
				}
				require.Equal(t, tc.status == 400, failover.RetryableOnSameAccount)
				require.False(t, c.GetBool(OpsSkipPassthroughKey))
				status, matched := failover.ApplyProtectedGatewayRule(c, rules, platform)
				require.True(t, matched)
				require.Equal(t, http.StatusTeapot, status)
				require.True(t, c.GetBool(OpsSkipPassthroughKey))
			} else {
				if tc.prompt {
					var prompt *PromptTooLongError
					require.ErrorAs(t, err, &prompt)
					require.Empty(t, prompt.Body)
					require.Empty(t, prompt.RequestID)
					require.False(t, c.GetBool(OpsSkipPassthroughKey))
					err = svc.WriteMappedClaudeError(c, account, prompt.StatusCode, prompt.RequestID, prompt.Body)
					require.Error(t, err)
					require.NotContains(t, err.Error(), antigravityPrivacyCanary)
				}
				if tc.path == "messages" {
					require.Equal(t, http.StatusTeapot, rec.Code)
					require.True(t, c.GetBool(OpsSkipPassthroughKey))
				} else {
					require.Equal(t, http.StatusBadRequest, rec.Code)
				}
			}
			require.NotContains(t, rec.Body.String(), antigravityPrivacyCanary)
			require.NotContains(t, fmt.Sprint(rec.Header()), antigravityPrivacyCanary)
			events, marshalErr := json.Marshal(c.MustGet(OpsUpstreamErrorsKey))
			require.NoError(t, marshalErr)
			require.NotContains(t, string(events), antigravityPrivacyCanary)
		})
	}
}

func TestAntigravityPrivacyRateLimitKeys(t *testing.T) {
	captureAntigravityPrivacyLogs(t)
	ctx := WithPrivacyProtection(context.Background())
	const alias = "local-model"
	const target = "claude-sonnet-4-6"
	const incoming = "gemini-" + antigravityPrivacyCanary
	body := []byte(fmt.Sprintf(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED","metadata":{"model":%q}},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"45s"}]}}`, incoming))
	for _, route := range []string{"smart_retry", "policy", "after_retry"} {
		t.Run(route, func(t *testing.T) {
			repo := &stubAntigravityAccountRepo{}
			cache := &stubSchedulerCache{}
			svc := &AntigravityGatewayService{accountRepo: repo, schedulerSnapshot: &SchedulerSnapshotService{cache: cache}}
			account := newAntigravityCompatAccount(AccountTypeOAuth)
			account.Credentials["model_mapping"] = map[string]any{alias: target, "gemini-*": "gemini-2.5-flash"}
			params := antigravityRetryLoopParams{ctx: ctx, account: account, requestedModel: alias, accountRepo: repo, isStickySession: true}
			start := time.Now()
			switch route {
			case "smart_retry":
				result := svc.handleSmartRetry(params, &http.Response{StatusCode: 429}, body, "", 0, nil)
				require.NotNil(t, result.switchError)
				require.Equal(t, target, result.switchError.RateLimitedModel)
				require.True(t, result.switchError.failoverError().ForceCacheBilling)
			case "policy":
				require.True(t, svc.handleAntigravityModelRateLimitBeforePolicy(params, 429, nil, body))
			case "after_retry":
				result := svc.handleUpstreamError(ctx, "[test]", account, 429, nil, body, alias, 0, "", true)
				require.NotNil(t, result)
				require.NotNil(t, result.SwitchError)
				require.Equal(t, target, result.SwitchError.RateLimitedModel)
			}
			require.Len(t, repo.modelRateLimitCalls, 1)
			require.Equal(t, target, repo.modelRateLimitCalls[0].modelKey)
			require.WithinDuration(t, start.Add(45*time.Second), repo.modelRateLimitCalls[0].resetAt, time.Second)
			require.Len(t, cache.setAccountCalls, 1)
			limits := cache.setAccountCalls[0].Extra[modelRateLimitsKey].(map[string]any)
			require.Len(t, limits, 1)
			require.Contains(t, limits, target)
			require.Equal(t, "gemini-2.5-flash", antigravityRateLimitModel(ctx, account, alias, "gemini-2.5-flash"))
			require.Equal(t, incoming, antigravityRateLimitModel(context.Background(), account, alias, incoming))
		})
	}
}
