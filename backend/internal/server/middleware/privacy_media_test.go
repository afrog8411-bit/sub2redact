package middleware

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyMediaBoundary(t *testing.T) {
	const email = "synthetic.user@outlook.com"
	const text = "contact " + email
	const key = "never-propagate"
	var pic bytes.Buffer
	require.NoError(t, png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	pic.WriteString(email)
	enc := base64.StdEncoding.EncodeToString
	file := enc([]byte(text))
	inline := enc(pic.Bytes())
	route := gin.New()
	calls := 0
	relay := func(c *gin.Context) {
		calls++
		req := c.Request
		require.NotContains(t, req.RequestURI, key)
		require.NotContains(t, req.URL.RawQuery, key)
		b, err := io.ReadAll(req.Body)
		require.NoError(t, err)

		require.Contains(t, string(b), inline)

		retry, err := req.GetBody()
		require.NoError(t, err)
		defer retry.Close()
		again, err := io.ReadAll(retry)
		require.NoError(t, err)
		require.Equal(t, b, again)
		require.Equal(t, b, c.MustGet(gin.BodyBytesKey))
		switch c.FullPath() {
		case "/v1beta/models/*modelAction":
			require.Equal(t, "alt=sse", req.URL.RawQuery)
			token := gjson.GetBytes(b, "contents.0.parts.0.text").String()
			require.Contains(t, token, "{{EMAIL_")
			c.Header("Content-Type", "text/event-stream")
			_, err = c.Writer.WriteString("data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"" + token + "\"}]},\"finishReason\":\"STOP\"}]}\n\n")
			require.NoError(t, err)
		case "/v1/chat/completions":
			content := gjson.GetBytes(b, "messages.0.content")
			require.Equal(t, file, content.Get("1.file.file_data").Str)
			require.Equal(t, email+".txt", content.Get("1.file.filename").Str)
			masked := content.Get("2.text").Str
			require.Contains(t, masked, "{{EMAIL_")
			require.NotContains(t, masked, email)
			c.JSON(200, gin.H{"choices": []any{gin.H{"message": gin.H{"role": "assistant", "content": masked}}}})
		default:
			t.Fatal("unexpected route")
		}
	}
	for _, p := range []string{"/v1/chat/completions", "/v1beta/models/*modelAction"} {
		route.POST(p, PrivacyResponse(), PrivacyRequest(), relay)
	}
	google := "/v1beta/models/gemini-2.5-flash:streamGenerateContent"
	parts := `{"contents":[{"parts":[{"text":"` + text + `"},{"inlineData":{"mimeType":"image/png","data":"` + inline + `"}}]}]}`
	chat := `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + inline + `"}},{"type":"file","file":{"filename":"` + email + `.txt","file_data":"` + file + `"}},{"type":"text","text":"` + text + `"}]}]}`
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{google + "?alt=sse&key=" + key, parts, 200},
		{"/v1/chat/completions", chat, 200},
		{google + "?alt=sse&alt=json", parts, 422},
		{google + "?other=data", parts, 422},
		{google, strings.Replace(parts, text, "API_KEY=sk-"+strings.Repeat("Sample12", 5), 1), 403},
		{"/v1/chat/completions", strings.Replace(chat, text, "API_KEY=sk-"+strings.Repeat("Sample12", 5), 1), 403},
	} {
		require.True(t, json.Valid([]byte(tc.body)))
		req := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		route.ServeHTTP(out, req)
		require.Equal(t, tc.code, out.Code, out.Body.String())
		if tc.code == 200 {
			require.Contains(t, out.Body.String(), text)
		}
	}
	require.Equal(t, 2, calls)
}
