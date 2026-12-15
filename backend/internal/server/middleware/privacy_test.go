package middleware

import (
	"bytes"
	"compress/gzip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const emailMarkerPattern = `\{\{EMAIL_[a-z2-7]{8}\}\}`

func TestPrivacyChatIngress(t *testing.T) {
	const email = "probe@outlook.com"
	for _, path := range []string{"/v1/chat/completions", "/chat/completions"} {
		for _, stream := range []bool{false, true} {
			router := gin.New()
			calls := 0
			router.POST(path, PrivacyResponse(), PrivacyRequest(), func(c *gin.Context) {
				calls++
				b, e := io.ReadAll(c.Request.Body)
				require.NoError(t, e)
				require.NotContains(t, string(b), email)
				require.Empty(t, c.GetHeader("Content-Encoding"))
				require.Equal(t, int64(len(b)), c.Request.ContentLength)
				replay, e := c.Request.GetBody()
				require.NoError(t, e)
				again, e := io.ReadAll(replay)
				require.NoError(t, e)
				require.Equal(t, b, again)
				s := gjson.GetBytes(b, "messages.0.content").String()
				require.Regexp(t, emailMarkerPattern, s)
				if stream {
					c.Header("Content-Type", "text/event-stream")
					c.Writer.WriteString(`data: {"choices":[{"index":0,"delta":{"content":"` + s + `"}}]}` + "\n\ndata: [DONE]\n\n")
					c.Writer.Flush()
				} else {
					c.JSON(200, gin.H{"choices": []gin.H{{"message": gin.H{"content": s}}}})
				}
			})
			var compressed bytes.Buffer
			w := gzip.NewWriter(&compressed)
			_, e := io.WriteString(w, `{"model":"fixture","messages":[{"role":"user","content":"`+email+`"}]}`)
			require.NoError(t, e)
			require.NoError(t, w.Close())
			req := httptest.NewRequest(http.MethodPost, path, &compressed)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Encoding", "gzip")
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			require.Equal(t, 200, res.Code)
			require.Contains(t, res.Body.String(), email)
			require.Equal(t, 1, calls)
			bad := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"m","messages":[],"tools":[]}`))
			bad.Header.Set("Content-Type", "application/json")
			res = httptest.NewRecorder()
			router.ServeHTTP(res, bad)
			require.Equal(t, 422, res.Code)
			require.Equal(t, 1, calls)
		}
	}
}

func TestPrivacyChatLimits(t *testing.T) {
	for _, tc := range []struct {
		body string
		code int
	}{{strings.Repeat("a", (2<<20)+1), 413}, {`{"model":"fixture","messages":[{"role":"user","content":"hello"}]}`, 503}} {
		router := gin.New()
		router.POST("/chat/completions", PrivacyResponse(), RequestBodyLimit(4<<20, httputil.NewBodyMemoryBudget(1<<20)), PrivacyRequest(), func(c *gin.Context) { t.Error("over-limit body reached relay") })
		req := httptest.NewRequest("POST", "/chat/completions", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, tc.code, res.Code)
	}
}
func TestPrivacyMessagesBeta(t *testing.T) {
	router := gin.New()
	router.POST("/v1/messages", PrivacyResponse(), PrivacyRequest(), func(c *gin.Context) {
		b, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.NotContains(t, string(b), "outlook.com")
		c.Status(204)
	})
	for _, tc := range []struct {
		query  string
		status int
	}{{"?beta=true", 204}, {"?beta=true&x=unexpected", 422}, {"?beta=true&beta=false", 422}} {
		req := httptest.NewRequest("POST", "/v1/messages"+tc.query, strings.NewReader(`{"model":"fixture","max_tokens":20,"messages":[{"role":"user","content":"probe@outlook.com"}]}`))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		require.Equal(t, tc.status, out.Code)
	}
}
