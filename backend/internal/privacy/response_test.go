package privacy

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const replyTag = "{{ADDRESS_abcde237}}"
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
		if tt.encoding != "" {
			// A protected response cannot bypass validation via compression.
			require.Error(t, err)
			require.Error(t, w.Finish())
			require.Empty(t, r.Body.String())
			continue
		}
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		require.Equal(t, body, r.Body.String())
	}
}
func TestPrivacyReplyDanglingBracket(t *testing.T) {
	for _, end := range []string{"", "data: [DONE]\n\n", "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"} {
		w, r := replyWriter("text/event-stream")
		_, err := w.WriteString("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"items{\"}}]}\n\n" + end)
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		var joined string
		for _, line := range strings.Split(r.Body.String(), "\n") {
			if strings.HasPrefix(line, "data: [DONE]") {
				break
			}
			joined += gjson.Get(strings.TrimPrefix(line, "data: "), "choices.0.delta.content").String()
		}
		require.Equal(t, "items{", joined)
	}
}

func TestPrivacyReplyBracketBeforeToken(t *testing.T) {
	w, r := replyWriter("text/event-stream")
	for _, piece := range []string{"{{unknown {" + replyTag[:6], replyTag[6:]} {
		_, err := w.WriteString(fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", piece))
		require.NoError(t, err)
	}
	require.NoError(t, w.Finish())
	var got string
	for _, line := range strings.Split(r.Body.String(), "\n") {
		got += gjson.Get(strings.TrimPrefix(line, "data: "), "choices.0.delta.content").String()
	}
	require.Equal(t, "{{unknown {"+replyValue, got)
}

func TestPrivacyNativeReplyJSON(t *testing.T) {
	for _, tc := range []struct{ p, body string }{
		{"responses", `{"error":null,"output_text":"VISIBLE","output":[{"type":"message","content":[{"type":"output_text","text":"VISIBLE","annotations":[{"text":"KEEP"}]}]},{"type":"function_call","arguments":"KEEP"},{"type":"reasoning","encrypted_content":"KEEP"}],"signature":"KEEP","id":9007199254740993}`},
		{"messages", `{"content":[{"type":"text","text":"VISIBLE"},{"type":"tool_use","input":{"text":"KEEP"}},{"type":"thinking","thinking":"KEEP","signature":"KEEP"}]}`},
		{"responses", `{"status":"failed","output_text":"KEEP"}`},
		{"messages", `{"type":"error","content":[{"type":"text","text":"KEEP"}]}`},
	} {
		w, r := replyWriter("application/json")
		w.x.Protocol = tc.p
		template := strings.ReplaceAll(tc.body, "KEEP", replyTag)
		_, err := w.WriteString(strings.ReplaceAll(template, "VISIBLE", replyTag))
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		// Failed provider envelopes can contain arbitrary text. Require a
		// fixed safe shape, with neither original values nor opaque markers.
		if strings.Contains(tc.body, `"status":"failed"`) || strings.Contains(tc.body, `"type":"error"`) {
			want := `{"status":"failed","error":{"type":"upstream_error","message":"Upstream request failed"}}`
			if tc.p == "messages" {
				want = `{"type":"error","error":{"type":"upstream_error","message":"Upstream request failed"}}`
			}
			require.JSONEq(t, want, r.Body.String())
			require.NotContains(t, r.Body.String(), replyTag)
			require.NotContains(t, r.Body.String(), replyValue)
			continue
		}
		require.Equal(t, strings.ReplaceAll(template, "VISIBLE", strings.Trim(strconv.Quote(replyValue), `"`)), r.Body.String())
	}
}
func TestPrivacyNativeReplySSE(t *testing.T) {
	for _, tc := range []struct{ protocol, delta, extra string }{
		{"responses", `{"type":"response.output_text.delta","sequence_number":321,"output_index":2,"content_index":%d,"delta":%q}`, `{"type":"response.function_call_arguments.delta","delta":"KEEP"}`},
		{"messages", `{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%q}}`, `{"type":"content_block_delta","index":1,"delta":{"type":"signature_delta","signature":"KEEP"}}`},
	} {
		for i := 1; i < len(replyTag); i++ {
			w, r := replyWriter("text/event-stream")
			w.x.Protocol = tc.protocol
			var wire, want strings.Builder
			for j, part := range []string{replyTag[:i], "other", replyTag[i:]} {
				index := j % 2
				fmt.Fprintf(&wire, "data: "+tc.delta+"\r\n\r\n", index, part)
				fmt.Fprintf(&want, "data: "+tc.delta+"\r\n\r\n", index, []string{"", "other", replyValue}[j])
			}
			extra := "data: " + strings.ReplaceAll(tc.extra, "KEEP", replyTag) + "\n\n"
			for _, b := range []byte(wire.String() + extra) {
				_, err := w.Write([]byte{b})
				require.NoError(t, err)
			}
			require.NoError(t, w.Finish())
			require.Equal(t, want.String()+extra, r.Body.String())
		}
	}
}
func TestPrivacyResponsesSnapshots(t *testing.T) {
	for _, tc := range []struct{ frame, path string }{
		{`{"type":"response.output_text.done","text":"TAG"}`, "text"},
		{`{"type":"response.content_part.done","part":{"type":"output_text","text":"TAG"}}`, "part.text"},
		{`{"type":"response.output_item.done","item":{"type":"message","content":[{"type":"output_text","text":"TAG"}]}}`, "item.content.0.text"},
		{`{"type":"response.completed","response":{"error":null,"output":[{"type":"message","content":[{"type":"output_text","text":"TAG"}]}]}}`, "response.output.0.content.0.text"},
	} {
		w, r := replyWriter("text/event-stream")
		w.x.Protocol = "responses"
		_, err := w.WriteString("data: " + strings.ReplaceAll(tc.frame, "TAG", replyTag) + "\n\n")
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		require.Equal(t, replyValue, gjson.Get(strings.TrimPrefix(r.Body.String(), "data: "), tc.path).Str)
	}
}

func TestPrivacyNativePreservesDanglingBracketEvents(t *testing.T) {
	for _, tc := range []struct{ protocol, wire string }{
		{"responses", `event: response.output_text.delta
data: {"type":"response.output_text.delta","sequence_number":23,"delta":"items{"}

event: response.output_text.done
data: {"type":"response.output_text.done","sequence_number":24,"text":"items{"}

`},
		{"messages", `event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"items{"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

`},
	} {
		w, r := replyWriter("text/event-stream")
		w.x.Protocol = tc.protocol
		_, err := w.WriteString(tc.wire)
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		require.Equal(t, tc.wire, r.Body.String())
	}
}

// A completed JSON response must be readable even while the caller is
// still performing usage accounting. A fragmented response must stay intact.
func TestPrivacyCompleteJSONBeforeHandlerReturns(t *testing.T) {
	for _, split := range []bool{false, true} {
		w, r := replyWriter("application/json")
		body := fmt.Sprintf(`{"choices":[{"message":{"content":"%s"}}]}`, replyTag)
		if split {
			_, err := w.WriteString(body[:15])
			require.NoError(t, err)
			require.Empty(t, r.Body.String())
			body = body[15:]
		}
		_, err := w.WriteString(body)
		require.NoError(t, err)
		require.Equal(t, replyValue, gjson.Get(r.Body.String(), "choices.0.message.content").Str)
		require.True(t, r.Flushed)
		before := r.Body.String()
		require.NoError(t, w.Finish())
		require.Equal(t, before, r.Body.String())
	}
}

func TestPrivacyJSONOverHTTPBeforeCleanup(t *testing.T) {
	release := make(chan struct{})
	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		w := NewWriter(c.Writer)
		w.Bind(&Exchange{values: map[string]string{replyTag: replyValue}})
		defer w.Finish()
		w.Header().Set("Content-Type", "application/json")
		for _, fragment := range []string{`{"choices":[{"message":{"content":"`, replyTag, `"}}]}`} {
			if _, err := w.WriteString(fragment); err != nil {
				t.Error(err)
				return
			}
		}
		<-release
	})
	srv := httptest.NewServer(router)
	defer srv.Close()
	defer close(release)
	cli := srv.Client()
	cli.Timeout = 3 * time.Second
	resp, err := cli.Get(srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, int64(len(data)), resp.ContentLength)
	require.Equal(t, replyValue, gjson.GetBytes(data, "choices.0.message.content").Str)
}

func TestPrivacyReplyMixedMarkersAndTemplates(t *testing.T) {
	const literal = "{{.User}} {{name}} {{EMAIL_abcdefgh}} {{TERM_abcdefg1}} {{OTHER_abcdefgh}} {"
	const tags = "{{TERM_abcdefgh}}{{PHONE_234567ab}}{{PERSON_abcdefgh}}{{EMAIL_abcdefg7}}" + replyTag
	w, r := replyWriter("text/event-stream")
	w.x.values["{{TERM_abcdefgh}}"] = "T"
	w.x.values["{{PHONE_234567ab}}"] = "P"
	w.x.values["{{PERSON_abcdefgh}}"] = "N"
	w.x.values["{{EMAIL_abcdefg7}}"] = "E"
	want := literal + "TPNE" + replyValue
	input := literal + tags
	require.True(t, w.fitsReply(input, len(want)))
	require.False(t, w.fitsReply(input, len(want)-1))
	for i := range len(input) {
		_, err := w.WriteString(fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", input[i:i+1]))
		require.NoError(t, err)
	}
	require.NoError(t, w.Finish())
	var got strings.Builder
	for _, line := range strings.Split(r.Body.String(), "\n") {
		got.WriteString(gjson.Get(strings.TrimPrefix(line, "data: "), "choices.0.delta.content").Str)
	}
	require.Equal(t, want, got.String())
}
