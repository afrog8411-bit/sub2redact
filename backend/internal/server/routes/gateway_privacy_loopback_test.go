package routes

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const emailMarkerPattern = `\{\{EMAIL_[a-z2-7]{8}\}\}`

var privacyMarker = regexp.MustCompile(`\{\{(EMAIL|PHONE|PERSON|ADDRESS|TERM)_[a-z2-7]{8}\}\}`)
var exactEmailMarker = regexp.MustCompile("^" + emailMarkerPattern + "$")

// The local fake provider deliberately echoes a previous request's token to
// a different client. Only the current request's own text may be restored.
func TestPrivacyLoopbackProvider(t *testing.T) {
	const emailA = "alpha-fixture@outlook.com"
	const emailB = "beta-fixture@outlook.com"
	captured := make(chan string, 4)
	var first string
	var mu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		captured <- string(b)
		token := gjson.GetBytes(b, "messages.0.content").String()
		content := token
		mu.Lock()
		if first == "" {
			first = token
		} else {
			content = first + " " + token
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(gin.H{"choices": []gin.H{{"message": gin.H{"content": content}}}})
	}))
	defer upstream.Close()
	router := gin.New()
	auth := func(c *gin.Context) {
		id := int64(1)
		if c.GetHeader("Authorization") == "Bearer fixture-b" {
			id = 2
		}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: id, Group: allowlistGroup(service.PlatformOpenAI, true, "fixture")})
	}
	relay := func(c *gin.Context) {
		res, e := upstream.Client().Post(upstream.URL, "application/json", c.Request.Body)
		require.NoError(t, e)
		defer res.Body.Close()
		data, e := io.ReadAll(res.Body)
		require.NoError(t, e)
		c.Data(res.StatusCode, "application/json", data)
	}
	router.POST("/v1/chat/completions", middleware.PrivacyResponse(), handler.OpsErrorLoggerMiddleware(nil), auth, middleware.PrivacyRequest(), middleware.GroupModelAllowlist(), relay)
	post := func(key, text string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"fixture","messages":[{"role":"user","content":"`+text+`"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer fixture-"+key)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		return out
	}
	for _, tc := range []struct{ key, email string }{{"a", emailA}, {"b", emailB}} {
		out := post(tc.key, tc.email)
		require.Equal(t, 200, out.Code)
		require.Len(t, captured, 1)
		raw := <-captured
		require.NotContains(t, raw, emailA)
		require.NotContains(t, raw, emailB)
		require.Regexp(t, emailMarkerPattern, raw)
		require.Contains(t, out.Body.String(), tc.email)
		if tc.key == "b" {
			require.NotContains(t, out.Body.String(), emailA)
			require.Regexp(t, emailMarkerPattern, out.Body.String())
		}
	}
	blocked := post("b", "API_KEY=sk-"+strings.Repeat("xy"+"7q29Qz", 5))
	require.Equal(t, 403, blocked.Code)
	require.Empty(t, captured)
}
