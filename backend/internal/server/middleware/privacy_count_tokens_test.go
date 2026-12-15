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

func TestPrivacyCountTokensResponse(t *testing.T) {
	const path = "/v1/messages/count_tokens"
	const body = `{"model":"fixture","messages":[{"role":"user","content":"probe@outlook.com"}]}`
	for _, compressed := range []bool{false, true} {
		router := gin.New()
		router.POST(path, PrivacyResponse(), PrivacyRequest(), func(c *gin.Context) {
			payload, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			token := gjson.GetBytes(payload, "messages.0.content").Str
			require.Regexp(t, emailMarkerPattern, token)
			if compressed {
				c.Header("Content-Encoding", "gzip")
			}
			// A misrouted inference response must not trigger text restoration.
			c.JSON(http.StatusOK, gin.H{"choices": []gin.H{{"message": gin.H{"content": token}}}})
		})
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		require.NotContains(t, out.Body.String(), "probe@outlook.com")
		if compressed {
			require.Equal(t, http.StatusBadGateway, out.Code)
			require.Empty(t, out.Header().Get("Content-Encoding"))
			require.Empty(t, out.Body.String())
		} else {
			require.Equal(t, http.StatusOK, out.Code)
			require.Regexp(t, emailMarkerPattern, out.Body.String())
		}
	}
}
