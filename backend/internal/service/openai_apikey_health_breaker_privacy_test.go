//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIAPIKeyHealthBreakerPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    *config.Config
		ctx    context.Context
		err    error
		status int
	}{
		{"gateway", privateRateLimitConfig(), context.Background(), &UpstreamFailoverError{StatusCode: 502, ResponseBody: []byte(rateLimitPrivateMarker)}, 502},
		{"protected context", &config.Config{}, context.WithoutCancel(WithPrivacyProtection(context.Background())), &OpenAIImagesUpstreamError{StatusCode: 429, Message: rateLimitPrivateMarker}, 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := json.Marshal(OpenAIAPIKeyHealthBreakerSettings{Enabled: true, WindowMinutes: 2, FailureThreshold: 3, CooldownMinutes: 5})
			require.NoError(t, err)
			repo, cache := &openAIAPIKeyHealthAccountRepo{}, &privacyTempCache{}
			svc := NewRateLimitService(repo, nil, tc.cfg, nil, cache)
			svc.SetSettingService(NewSettingService(&openAIAPIKeyHealthSettingRepo{value: string(encoded)}, tc.cfg))
			svc.SetOpenAIAPIKeyHealthCache(&openAIAPIKeyHealthCacheStub{tripped: true})
			account := openAIHealthPoolAccount()
			require.True(t, svc.ObserveOpenAIAPIKeyHealthFailure(tc.ctx, account, tc.err))
			require.NotContains(t, repo.reason, rateLimitPrivateMarker)
			require.Equal(t, repo.reason, account.TempUnschedulableReason)
			var stored TempUnschedState
			require.NoError(t, json.Unmarshal([]byte(repo.reason), &stored))
			require.Equal(t, &stored, cache.state)
			require.Equal(t, tc.status, stored.StatusCode)
			require.Equal(t, openAIAPIKeyHealthBreakerReason, stored.MatchedKeyword)
			require.Equal(t, int64(3), stored.TriggerCount)
			require.Equal(t, 3, stored.TriggerThreshold)
			require.Equal(t, 2, stored.TriggerWindowMinutes)
			require.Equal(t, int64(300), stored.UntilUnix-stored.TriggeredAtUnix)
		})
	}
}
