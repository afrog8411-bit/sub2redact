//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type protectedModerationRepo struct {
	contentModerationHandlerTestRepo
	protected chan bool
}

func (r *protectedModerationRepo) CreateLog(ctx context.Context, log *service.ContentModerationLog) error {
	r.protected <- service.PrivacyProtectedContext(ctx)
	return r.contentModerationHandlerTestRepo.CreateLog(ctx, log)
}

func TestContentModerationPrivacyDetachedRecords(t *testing.T) {
	repo := &protectedModerationRepo{protected: make(chan bool, 2)}
	svc := service.NewContentModerationService(
		&contentModerationHandlerSettingRepo{values: map[string]string{
			service.SettingKeyRiskControlEnabled:      "true",
			service.SettingKeyContentModerationConfig: `{"all_groups":true}`,
		}}, repo, nil, nil, nil, nil, nil, nil,
	)
	t.Cleanup(svc.Stop)
	h := &OpenAIGatewayHandler{contentModerationService: svc}
	apiKey := &service.APIKey{ID: 55, Name: "private-key-name", User: &service.User{ID: 11}}
	c := newTestGinContext()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(string(ctxkey.PrivacyProtected), true)
	service.MarkOpsCyberPolicy(c, service.CyberPolicyMark{Message: "private-message", Body: "private-body", UpstreamStatus: 400})
	h.recordCyberPolicyIfMarked(c, apiKey, nil, nil, "model", false, nil, service.ChannelUsageFields{}, "")
	image := newTestGinContext()
	image.Request = httptest.NewRequestWithContext(service.WithPrivacyProtection(context.Background()), http.MethodPost, "/v1/images/generations", nil)
	h.recordOpenAIImagesSafetyRefusal(image, apiKey, nil, "model", "private-prompt", &service.OpenAIImagesUpstreamError{
		StatusCode: 400, Code: "content_policy_violation", Message: "private-upstream",
	})
	require.Eventually(t, func() bool { return len(repo.logSnapshot()) == 2 }, 2*time.Second, 10*time.Millisecond)
	for _, log := range repo.logSnapshot() {
		require.True(t, <-repo.protected)
		require.True(t, log.Flagged)
		require.EqualValues(t, 55, *log.APIKeyID)
		require.Empty(t, log.InputExcerpt)
		require.Empty(t, log.APIKeyName)
		require.NotContains(t, log.Error, "private")
	}
}
