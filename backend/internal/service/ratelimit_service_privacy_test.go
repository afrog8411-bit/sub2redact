//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const rateLimitPrivateMarker = "private-upstream-canary"

func privateRateLimitConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Gateway.ChatPrivacyPilot = true
	return cfg
}

type privacyTempCache struct {
	TempUnschedCache
	state *TempUnschedState
}

func (c *privacyTempCache) SetTempUnsched(_ context.Context, _ int64, state *TempUnschedState) error {
	c.state = state
	return nil
}

func (c *privacyTempCache) GetTempUnsched(context.Context, int64) (*TempUnschedState, error) {
	return c.state, nil
}

func TestRateLimitPrivacyAccountErrors(t *testing.T) {
	for _, tc := range []struct {
		name, platform string
		status         int
		body, category string
	}{
		{"organization", PlatformAnthropic, 400, `{"error":{"message":"organization has been disabled private-upstream-canary"}}`, "Organization disabled"},
		{"credit", PlatformAnthropic, 400, `{"error":{"message":"credit balance private-upstream-canary"}}`, "Credit balance"},
		{"verification", PlatformAnthropic, 400, `{"error":{"message":"identity verification is required private-upstream-canary"}}`, "Identity verification"},
		{"revoked", PlatformOpenAI, 401, `{"error":{"code":"token_revoked","message":"private-upstream-canary"}}`, "Token revoked"},
		{"unauthorized", PlatformOpenAI, 401, `{"detail":"Unauthorized","error":{"message":"private-upstream-canary"}}`, "Unauthorized"},
		{"auth", PlatformOpenAI, 401, `{"error":{"message":"private-upstream-canary"}}`, "Authentication failed"},
		{"payment", PlatformOpenAI, 402, `{"error":{"message":"private-upstream-canary"}}`, "Payment required"},
		{"raw 403", PlatformAnthropic, 403, `{"unknown":"private-upstream-canary"}`, "Access forbidden"},
		{"validation", PlatformAntigravity, 403, `{"error":{"message":"VALIDATION_REQUIRED private-upstream-canary","details":[{"metadata":{"validation_url":"https://example.invalid/private-upstream-canary"}}]}}`, "Validation required"},
		{"custom", PlatformOpenAI, 502, `{"error":{"message":"private-upstream-canary"}}`, "Custom error code"},
		{"custom overload", PlatformOpenAI, 529, `{"error":{"message":"private-upstream-canary"}}`, "Custom error code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &rateLimitAccountRepoStub{}
			svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, nil)
			account := &Account{ID: 21, Platform: tc.platform, Type: AccountTypeAPIKey}
			if tc.status >= 500 {
				account.Credentials = map[string]any{"custom_error_codes_enabled": true}
			}
			require.True(t, svc.HandleUpstreamError(context.Background(), account, tc.status, nil, []byte(tc.body)))
			require.Equal(t, 1, repo.setErrorCalls)
			require.NotContains(t, repo.lastErrorMsg, rateLimitPrivateMarker)
			require.Contains(t, repo.lastErrorMsg, strconv.Itoa(tc.status))
			require.Contains(t, repo.lastErrorMsg, tc.category)
			if tc.platform == PlatformAntigravity {
				require.Equal(t, forbiddenTypeValidation, classifyForbiddenType(repo.lastErrorMsg))
				require.Empty(t, extractValidationURL(repo.lastErrorMsg))
			}
		})
	}
}

func TestRateLimitPrivacy403LogsAndEscalation(t *testing.T) {
	var logs bytes.Buffer
	original, output, flags := slog.Default(), log.Writer(), log.Flags()
	defer func() {
		slog.SetDefault(original)
		log.SetOutput(output)
		log.SetFlags(flags)
	}()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	h := newOpenAI403TestHarness(t, 31, 1, 3)
	h.svc.cfg = privateRateLimitConfig()
	require.False(t, h.handle(`{"cloudflare_error":true,"code":1010,"message":"private-upstream-canary"}`))
	require.False(t, h.handle(`<html><body>private-upstream-canary</body></html>`))
	h.requireNoAccountPenalty(t)
	require.True(t, h.handle(`{"error":{"message":"private-upstream-canary"}}`))
	require.Equal(t, 1, h.repo.tempCalls)
	require.Contains(t, h.repo.lastTempReason, "403")
	require.True(t, h.handle("private-upstream-canary"))
	require.Equal(t, 1, h.repo.setErrorCalls)
	require.Contains(t, h.repo.lastErrorMsg, "403")
	require.NotContains(t, h.repo.lastTempReason+h.repo.lastErrorMsg, rateLimitPrivateMarker)
	require.NotContains(t, logs.String(), rateLimitPrivateMarker)
}

func TestRateLimitPrivacyTempRule(t *testing.T) {
	for _, scope := range []string{TempUnschedScopeAccount, TempUnschedScopeModel} {
		t.Run(scope, func(t *testing.T) {
			repo, cache := &commandCodeRateLimitRepo{}, &privacyTempCache{}
			svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, cache)
			account := newTempUnschedScopeAccount(scope, map[string]any{"keywords": []any{rateLimitPrivateMarker}})
			require.True(t, svc.HandleUpstreamError(context.Background(), account, 503, nil, []byte(rateLimitPrivateMarker), "gpt-4o"))
			reason := repo.lastTempReason
			if scope == TempUnschedScopeModel {
				require.Zero(t, repo.tempCalls)
				require.Nil(t, cache.state)
				reason = repo.reasons["gpt-4o"]
			}
			var state TempUnschedState
			require.NoError(t, json.Unmarshal([]byte(reason), &state))
			require.NotContains(t, reason, rateLimitPrivateMarker)
			require.Equal(t, scope, state.Scope)
			require.Equal(t, 503, state.StatusCode)
			require.Equal(t, 0, state.RuleIndex)
			require.Equal(t, int64(600), state.UntilUnix-state.TriggeredAtUnix)
			if scope == TempUnschedScopeAccount {
				require.Equal(t, &state, cache.state)
			}
		})
	}
}

func TestRateLimitPrivacyLegacyTempCache(t *testing.T) {
	until := time.Now().Add(time.Hour)
	for _, reason := range []string{rateLimitPrivateMarker, `{"status_code":401,"error_message":"private-upstream-canary","matched_keyword":"private-upstream-canary"}`} {
		repo := &dbFallbackRepoStub{dbAccount: &Account{ID: 2, TempUnschedulableUntil: &until, TempUnschedulableReason: reason}}
		cache := &privacyTempCache{}
		svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, cache)
		state, err := svc.GetTempUnschedStatus(context.Background(), 2)
		require.NoError(t, err)
		require.Equal(t, until.Unix(), state.UntilUnix)
		require.NotContains(t, state.ErrorMessage+state.MatchedKeyword, rateLimitPrivateMarker)
		require.Equal(t, state, cache.state)
		again, err := svc.GetTempUnschedStatus(context.Background(), 2)
		require.NoError(t, err)
		require.Equal(t, state, again)
	}
}

func TestRateLimitPrivacyOAuthAndProviderCooldown(t *testing.T) {
	for _, tc := range []struct {
		name         string
		account      *Account
		status       int
		body, prefix string
		disable      bool
	}{
		{"oauth", &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "mock"}}, 401, `{"error":{"message":"private-upstream-canary"}}`, "OAuth 401", true},
		{"balance", newCNQuotaExhaustedTestAccount(0), 429, `{"error":{"message":"insufficient balance private-upstream-canary"}}`, cnBalanceLowReasonPrefix, false},
		{"quota", newCNQuotaExhaustedTestAccount(0), 403, `{"error":{"message":"usage limit private-upstream-canary"}}`, cnQuotaExhaustedReasonPrefix, true},
		{"command code", commandCodeUsageAccount(), 429, `{"error":{"message":"usage limit private-upstream-canary. Resets in 1h"}}`, commandCodeUsageLimitReason, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &rateLimitAccountRepoStub{}
			svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, nil)
			require.Equal(t, tc.disable, svc.HandleUpstreamError(context.Background(), tc.account, tc.status, http.Header{}, []byte(tc.body)))
			require.Equal(t, 1, repo.tempCalls)
			require.Zero(t, repo.setErrorCalls)
			require.NotContains(t, repo.lastTempReason, rateLimitPrivateMarker)
			require.Contains(t, repo.lastTempReason, tc.prefix)
		})
	}
}

func TestRateLimitPrivacyPlanType(t *testing.T) {
	for _, plan := range []string{"free", "pro", "self_serve_business_usage_based", rateLimitPrivateMarker} {
		t.Run(plan, func(t *testing.T) {
			repo := &openAI429SnapshotRepo{}
			svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, nil)
			account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"plan_type": "plus"}}
			body := []byte(`{"error":{"type":"usage_limit_reached","message":"private-upstream-canary","plan_type":"` + plan + `","resets_at":1999999999}}`)
			require.False(t, svc.HandleUpstreamError(context.Background(), account, 429, nil, body))
			require.Equal(t, account.ID, repo.rateLimitedID)
			if plan == rateLimitPrivateMarker {
				require.Empty(t, repo.bulkUpdatedIDs)
				require.Equal(t, "plus", account.GetCredential("plan_type"))
			} else {
				require.Equal(t, plan, account.GetCredential("plan_type"))
				require.Equal(t, plan, repo.bulkUpdatedPayload.Credentials["plan_type"])
			}
		})
	}
}

func TestRateLimitPrivacyContextAndLegacyBehavior(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	body := []byte(`{"error":{"message":"private-upstream-canary"}}`)
	ctx := context.Background()
	require.True(t, svc.HandleUpstreamError(ctx, account, 401, nil, body))
	require.Contains(t, repo.lastErrorMsg, rateLimitPrivateMarker)
	require.True(t, svc.HandleUpstreamError(context.WithoutCancel(WithPrivacyProtection(ctx)), account, 401, nil, body))
	require.NotContains(t, repo.lastErrorMsg, rateLimitPrivateMarker)
}

func TestRateLimitPrivacyRecoverySignals(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, nil)
	account := &Account{ID: 4, Type: AccountTypeAPIKey, Platform: PlatformGrok, Status: StatusError}
	svc.handleAuthError(context.Background(), account, "reauthorize: private-upstream-canary")
	require.NotContains(t, repo.lastErrorMsg, rateLimitPrivateMarker)
	account.ErrorMessage = repo.lastErrorMsg
	require.True(t, accountGrokNeedsReauth(account))
	svc.handleCustomErrorCode(context.Background(), account, 502, "invalid_client private-upstream-canary")
	require.Contains(t, repo.lastErrorMsg, "invalid_client")
	require.NotContains(t, repo.lastErrorMsg, rateLimitPrivateMarker)

	credentials := newTempUnschedScope401Account(PlatformGemini, TempUnschedScopeAccount)
	body := []byte(`{"error":{"message":"unauthorized private-upstream-canary"}}`)
	require.True(t, svc.HandleTempUnschedulable(context.Background(), credentials, 401, body))
	require.NotContains(t, repo.lastTempReason, rateLimitPrivateMarker)
	credentials.TempUnschedulableReason = repo.lastTempReason
	require.False(t, svc.HandleTempUnschedulable(context.Background(), credentials, 401, body))
}

func TestRateLimitPrivacyClineWallet(t *testing.T) {
	repo := &commandCodeRateLimitRepo{}
	svc := NewRateLimitService(repo, nil, privateRateLimitConfig(), nil, nil)
	account := clineTestAccount(9)
	body := []byte(`{"error":{"code":"insufficient_credits","message":"private-upstream-canary"}}`)
	require.False(t, svc.HandleUpstreamError(context.Background(), account, 402, nil, body, "deepseek/deepseek-v4-flash"))
	require.Equal(t, clineCreditsReason, repo.reasons[clineCreditsRateLimitKey])
	require.Zero(t, repo.tempCalls)
	require.Zero(t, repo.setErrorCalls)
}
