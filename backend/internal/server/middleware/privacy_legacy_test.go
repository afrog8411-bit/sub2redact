package middleware

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyLegacyToolHistoryRejection(t *testing.T) {
	router := gin.New()
	router.POST("/v1/chat/completions", PrivacyResponse(), PrivacyRequest(), func(c *gin.Context) { t.Fatal("unverified tool marker forwarded") })
	const marker = "[[SR:9f61d50b9070f4442761b30410e1eb96]]"
	body := `{"model":"m","messages":[{"role":"user","content":"replay@outlook.com"},{"role":"assistant","tool_calls":[{"id":"call_a","type":"function","function":{"name":"find","arguments":"{\"email\":\"` + marker + `\"}"}}]}]}`
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	router.ServeHTTP(out, req)
	require.Equal(t, 422, out.Code)
	require.Equal(t, "privacy_legacy_tool_history", gjson.Get(out.Body.String(), "error.type").Str)
	require.NotContains(t, out.Body.String(), marker)
	require.NotContains(t, out.Body.String(), "outlook")
}
