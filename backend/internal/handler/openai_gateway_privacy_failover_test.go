package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestProtectedOpenAIExhaustedRuleUsesStatusOnly(t *testing.T) {
	for _, stream := range []bool{false, true} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set("sub2redact.protected", true)
		rule := newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "must-not-leak")
		rule.Keywords = []string{"proxy limit"}
		rule.MatchMode = model.MatchModeAll
		rule.SkipMonitoring = true
		rule.PassthroughBody = true
		h := newBodyLimitPassthroughHandler(t, rule)
		h.handleFailoverExhausted(c, bodyLimitFailoverTestError(), stream)
		if !stream {
			require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		}
		require.True(t, c.GetBool(service.OpsSkipPassthroughKey))
		require.Contains(t, rec.Body.String(), "Upstream request failed")
		require.NotContains(t, rec.Body.String(), "must-not-leak")
		require.NotContains(t, rec.Body.String(), "proxy limit")
	}
}
