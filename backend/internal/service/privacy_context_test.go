//go:build unit

package service

import (
	"context"
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrivacyOpsSnapshots(t *testing.T) {
	const secret = "customer-synthetic-only@example.invalid"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := WithPrivacyProtection(context.Background())
	c.Request = httptest.NewRequestWithContext(ctx, "POST", "/v1/messages", nil)
	require.True(t, PrivacyProtectedContext(context.WithoutCancel(ctx)))
	require.True(t, IsPrivacyProtected(c))
	setOpsUpstreamError(c, 429, secret, secret)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{Kind: "retry", UpstreamStatusCode: 429, AccountID: 9,
		Message: secret, Detail: secret, ReportedHeaders: map[string]string{"custom": secret},
		UpstreamURL: secret, UpstreamResponseBody: secret, UpstreamRequestID: secret})
	MarkOpsStreamFailure(c, "upstream_error", "retry", secret, 429)
	require.Equal(t, 429, c.GetInt(OpsUpstreamStatusCodeKey))
	require.Empty(t, c.GetString(OpsUpstreamErrorDetailKey))
	require.Empty(t, c.GetString(OpsUpstreamErrorMessageKey))
	stream, ok := GetOpsStreamError(c)
	require.True(t, ok)
	require.Equal(t, 429, stream.IntendedStatus)
	require.Empty(t, stream.Message)
	require.Empty(t, stream.UpstreamDetail)
	require.Empty(t, stream.UpstreamMessage)
	events := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
	require.Len(t, events, 1)
	require.Equal(t, int64(9), events[0].AccountID)
	data, err := json.Marshal(events)
	require.NoError(t, err)
	require.NotContains(t, string(data), secret)
}

func TestPrivacyUsageTrace(t *testing.T) {
	ctx := context.Background()
	account := &Account{Extra: map[string]any{AccountExtraUpstreamRequestIDHeader: "X-Provider-Trace"}}
	headers := http.Header{"X-Provider-Trace": []string{"fixture@example.test"}}
	require.NotNil(t, optionalUsageTrace(ctx, nil, account, headers, false))
	require.Nil(t, optionalUsageTrace(WithPrivacyProtection(ctx), nil, account, headers, false))
	require.Nil(t, optionalUsageTrace(ctx, &config.Config{Gateway: config.GatewayConfig{ChatPrivacyPilot: true}}, account, headers, false))
}
