package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyInputTokensExactSubpath(t *testing.T) {
	const body = `{"model":"gpt-4.1","input":"probe@outlook.com"}`
	for _, prefix := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses"} {
		router := gin.New()
		calls := 0
		relay := func(c *gin.Context) {
			calls++
			raw, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			token := gjson.GetBytes(raw, "input").Str
			require.Regexp(t, emailMarkerPattern, token)
			require.False(t, gjson.GetBytes(raw, "store").Exists())
			require.Equal(t, int64(len(raw)), c.Request.ContentLength)
			replay, err := c.Request.GetBody()
			require.NoError(t, err)
			defer replay.Close()
			again, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.Equal(t, raw, again)
			require.Equal(t, raw, c.MustGet(gin.BodyBytesKey))
			if c.GetHeader("X-Test-Compression") == "yes" {
				c.Header("Content-Encoding", "gzip")
			}
			c.JSON(200, gin.H{"input_tokens": 23, "output_text": token})
		}
		router.POST(prefix+"/*subpath", PrivacyResponse(), PrivacyRequest(), relay)
		router.GET(prefix+"/*subpath", PrivacyResponse(), PrivacyRequest(), relay)
		request := func(method, suffix string, compressed bool) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, prefix+suffix, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if compressed {
				req.Header.Set("X-Test-Compression", "yes")
			}
			out := httptest.NewRecorder()
			router.ServeHTTP(out, req)
			return out
		}
		for _, suffix := range []string{
			"/compact", "/compact/input_tokens", "/other", "/input_tokens/extra", "/input_tokens/",
			"/input_tokens?beta=true", "/input_tokens?", "/input_tokens?other=x", "/INPUT_TOKENS",
			"/%69nput_tokens", "/input%5ftokens", "//input_tokens", "/responses/input_tokens", "/x/../input_tokens",
		} {
			out := request(http.MethodPost, suffix, false)
			require.Equal(t, 422, out.Code, prefix+suffix)
			require.Contains(t, out.Body.String(), "privacy_unsupported")
		}
		require.Equal(t, 422, request(http.MethodGet, "/input_tokens", false).Code)
		require.Zero(t, calls)
		ok := request(http.MethodPost, "/input_tokens", false)
		require.Equal(t, 200, ok.Code, prefix)
		require.NotContains(t, ok.Body.String(), "probe@outlook.com")
		require.Regexp(t, emailMarkerPattern, ok.Body.String())
		bad := request(http.MethodPost, "/input_tokens", true)
		require.Equal(t, 502, bad.Code)
		require.Empty(t, bad.Body.String())
		require.Equal(t, 2, calls)
	}
}
