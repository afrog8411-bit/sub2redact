package privacy

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const replyTag = "[[SR:0123456789abcdef0123456789abcdef]]"
const replyValue = "雪\"\\\n人"

func replyWriter(media string) (*Writer, *httptest.ResponseRecorder) {
	r := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(r)
	w := NewWriter(c.Writer)
	w.Bind(&Exchange{values: map[string]string{replyTag: replyValue}})
	w.Header().Set("Content-Type", media+"; charset=utf-8")
	return w, r
}
func TestPrivacyReplyJSON(t *testing.T) {
	w, r := replyWriter("application/json")
	w.Header().Set("Content-Length", "11")
	body := fmt.Sprintf(`{"choices":[{"message":{"content":"Hi %s","tool_calls":[{"arguments":"%s"}]}},{"message":{"content":"%s"}}],"usage":{"total_tokens":45}}`, replyTag, replyTag, replyTag)
	w.WriteHeaderNow()
	for _, b := range []byte(body) {
		_, err := w.Write([]byte{b})
		require.NoError(t, err)
	}
	require.NoError(t, w.Finish())
	require.NoError(t, w.Finish())
	require.Empty(t, r.Result().Header.Get("Content-Length"))
	require.True(t, gjson.Valid(r.Body.String()))
	data := gjson.Parse(r.Body.String())
	require.Equal(t, "Hi "+replyValue, data.Get("choices.0.message.content").String())
	require.Equal(t, replyValue, data.Get("choices.1.message.content").String())
	require.Equal(t, replyTag, data.Get("choices.0.message.tool_calls.0.arguments").String())
	require.Equal(t, int64(45), data.Get("usage.total_tokens").Int())
}
func TestPrivacyReplySplit(t *testing.T) {
	for n := 1; n < len(replyTag); n++ {
		w, r := replyWriter("text/event-stream")
		emit := func(i int, s string) {
			line := fmt.Sprintf("data: {\"choices\":[{\"index\":%d,\"delta\":{\"content\":%q}}]}\r\n\r\n", i, s)
			for _, b := range []byte(line) {
				_, err := w.Write([]byte{b})
				require.NoError(t, err)
			}
			w.Flush()
		}
		emit(0, "雪"+replyTag[:n])
		require.Contains(t, r.Body.String(), "雪")
		emit(1, "other")
		emit(0, replyTag[n:]+"!")
		_, err := w.WriteString("data: [DONE]\n\n")
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		got := map[int]string{}
		for _, line := range strings.Split(r.Body.String(), "\n") {
			if strings.HasPrefix(line, "data: {") {
				s := strings.TrimPrefix(line, "data: ")
				require.True(t, gjson.Valid(s))
				c := gjson.Get(s, "choices.0")
				got[int(c.Get("index").Int())] += c.Get("delta.content").String()
			}
		}
		require.Equal(t, map[int]string{0: "雪" + replyValue + "!", 1: "other"}, got)
		require.True(t, r.Flushed)
		require.True(t, strings.HasSuffix(r.Body.String(), "data: [DONE]\n\n"))
	}
}
func TestPrivacyReplyPassthrough(t *testing.T) {
	body := fmt.Sprintf(`{"choices":[{"message":{"content":"%s"}}]}`, replyTag)
	for _, tt := range []struct {
		status          int
		media, encoding string
	}{{400, "application/json", ""}, {200, "text/plain", ""}, {200, "application/json", "gzip"}} {
		w, r := replyWriter(tt.media)
		w.Header().Set("Content-Encoding", tt.encoding)
		w.WriteHeader(tt.status)
		_, err := w.WriteString(body)
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		require.Equal(t, body, r.Body.String())
	}
}
func TestPrivacyReplyDanglingBracket(t *testing.T) {
	for _, end := range []string{"", "data: [DONE]\n\n", "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"} {
		w, r := replyWriter("text/event-stream")
		_, err := w.WriteString("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"items[\"}}]}\n\n" + end)
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		var joined string
		for _, line := range strings.Split(r.Body.String(), "\n") {
			if strings.HasPrefix(line, "data: [DONE]") {
				break
			}
			joined += gjson.Get(strings.TrimPrefix(line, "data: "), "choices.0.delta.content").String()
		}
		require.Equal(t, "items[", joined)
	}
}

func TestPrivacyReplyBracketBeforeToken(t *testing.T) {
	w, r := replyWriter("text/event-stream")
	for _, piece := range []string{"[[SR:unknown " + replyTag[:6], replyTag[6:]} {
		_, err := w.WriteString(fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", piece))
		require.NoError(t, err)
	}
	require.NoError(t, w.Finish())
	var got string
	for _, line := range strings.Split(r.Body.String(), "\n") {
		got += gjson.Get(strings.TrimPrefix(line, "data: "), "choices.0.delta.content").String()
	}
	require.Equal(t, "[[SR:unknown "+replyValue, got)
}
