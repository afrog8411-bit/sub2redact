package privacy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyReplyEncoding(t *testing.T) {
	for _, tc := range []struct {
		name          string
		enc           []string
		flush, noHits bool
	}{
		{"br", []string{"br"}, false, false},
		{"chain", []string{"identity, gzip"}, true, false},
		{"multiple", []string{"identity", "zstd"}, false, false},
		{"no hits", []string{"gzip"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, r := replyWriter("text/event-stream")
			if tc.noHits {
				w.Bind(&Exchange{Protocol: "chat"})
			}
			w.Header()["Content-Encoding"] = tc.enc
			w.Header().Set("Content-Length", "123")
			if tc.flush {
				w.Flush()
			}
			_, err := w.WriteString("opaque")
			require.Error(t, err)
			require.ErrorIs(t, w.Finish(), err)
			require.False(t, w.Written())
			require.Empty(t, r.Body.String())
			require.Empty(t, r.Header().Get("Content-Encoding"))
			require.Empty(t, r.Header().Get("Content-Length"))
		})
	}
	w, r := replyWriter("Application/JSON ")
	w.Header().Set("Content-Encoding", " Identity ")
	_, err := w.WriteString(`{"choices":[{"message":{"content":"` + replyTag + `"}}]}`)
	require.NoError(t, err)
	require.NoError(t, w.Finish())
	require.Equal(t, replyValue, gjson.Get(r.Body.String(), "choices.0.message.content").Str)

	w, r = replyWriter("application/json")
	w.Bind(nil)
	w.Header().Set("Content-Encoding", "gzip")
	_, err = w.WriteString("opaque")
	require.NoError(t, err)
	require.NoError(t, w.Finish())
	require.Equal(t, "opaque", r.Body.String())
}

func TestPrivacyReplyRejectsMalformed(t *testing.T) {
	for _, tc := range []struct{ name, media, body string }{
		{"truncated JSON", "application/json", `{"choices":[{"message":{"content":"private\`},
		{"invalid UTF8", "application/json", "{\"text\":\"private\xff\"}"},
		{"extra JSON", "application/json", `{"text":"private"}{}`},
		{"bad JSON escape", "application/json", `{"text":"private\x01"}`},
		{"partial data", "text/event-stream", "data: {\"text\":\"private\xe9\x9b"},
		{"partial escape", "text/event-stream", "data: {\"text\":\"private\\\n\n"},
		{"bad data", "text/event-stream", "event: message\ndata: private\n\n"},
		{"two values", "text/event-stream", "data: {\"text\":\"private\"}\ndata: {}\n\n"},
		{"bad UTF8 data", "text/event-stream", "data: {\"text\":\"private\xff\"}\r\n\r\n"},
		{"bad UTF8 comment", "text/event-stream", ": private\xff\n\n"},
		{"no event boundary", "text/event-stream", "data: {\"text\":\"private\"}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, r := replyWriter(tc.media)
			w.Header().Set("Content-Length", "123")
			_, _ = w.WriteString(tc.body)
			err := w.Finish()
			require.Error(t, err)
			require.ErrorIs(t, w.Finish(), err)
			require.NotContains(t, err.Error(), "private")
			require.Empty(t, r.Body.String())
			require.Empty(t, r.Header().Get("Content-Length"))
			require.Nil(t, w.x)
			require.Nil(t, w.buf)
		})
	}
}

func TestPrivacyReplyStreamFraming(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n", "\r"} {
		w, r := replyWriter("Text/Event-Stream")
		w.x.Protocol = "responses"
		lines := []string{"\ufeff: keepalive", "", "id: 7", "retry: 2500", "event: response.output_text.delta",
			`data: {"type": "response.output_text.delta",`, ": comment", `data:"delta":"` + replyTag + `"}`, "", "data: [DONE]", "", ""}
		wire := strings.Join(lines, ending)
		for _, b := range []byte(wire) {
			_, err := w.Write([]byte{b})
			require.NoError(t, err)
		}
		require.NoError(t, w.Finish())
		encoded, _ := json.Marshal(replyValue)
		require.Equal(t, strings.Replace(wire, `"`+replyTag+`"`, string(encoded), 1), r.Body.String())
	}
}

func TestPrivacyReplyStreamInterrupted(t *testing.T) {
	w, r := replyWriter("text/event-stream")
	const valid = "data: {\"choices\":[{\"delta\":{\"content\":\"first\"}}]}\n\n"
	_, err := w.WriteString(valid)
	require.NoError(t, err)
	w.Flush()
	require.Equal(t, valid, r.Body.String())
	_, _ = w.WriteString("event: message\ndata: {\"private\":\"\xe9\x9b")
	w.Flush()
	require.Error(t, w.Finish())
	require.True(t, utf8.Valid(r.Body.Bytes()))
	require.Equal(t, http.StatusOK, r.Code)
	require.Equal(t, 1, strings.Count(r.Body.String(), valid))
	require.NotContains(t, r.Body.String(), "private")
	require.Contains(t, r.Body.String(), `"error"`)
}

func TestPrivacyReplyErrorsAndRoles(t *testing.T) {
	for _, tc := range []struct{ p, event, shape string }{
		{"chat", "", `{"status":"failed","choices":[{"message":{"content":"TAG"}}]}`},
		{"chat", "", `{"choices":[{"message":{"role":"tool","content":"TAG"}}]}`},
		{"chat", "", `{"choices":[{"error":{"code":500},"message":{"content":"TAG"}}]}`},
		{"responses", "", `{"output":[{"type":"message","role":"user","content":[{"type":"output_text","text":"TAG"}]}]}`},
		{"messages", "", `{"role":"user","content":[{"type":"text","text":"TAG"}]}`},
		{"chat", "error", `{"choices":[{"delta":{"content":"TAG"}}]}`},
		{"responses", "response.failed", `{"type":"response.output_text.delta","delta":"TAG"}`},
		{"messages", "error", `{"type":"content_block_delta","delta":{"type":"text_delta","text":"TAG"}}`},
		{"messages", "message_start", `{"type":"message_start","message":{"type":"error","content":[{"type":"text","text":"TAG"}]}}`},
		{"chat", "", `{"error":null,"\u0065rror":{"code":500},"choices":[{"message":{"content":"TAG"}}]}`},
		{"chat", "", `{"choices":[{"message":{"role":"assistant","role":"tool","content":"TAG"}}]}`},
		{"messages", "", `{"content":[{"type":"text","text":"TAG","type":"thinking","signature":"TAG"}]}`},
		{"messages", "content_block_delta", `{"type":"content_block_delta","delta":{"type":"text_delta","text":"TAG","type":"signature_delta"}}`},
		{"responses", "response.output_text.delta", `{"type":"response.output_text.delta","delta":"TAG","type":"response.function_call_arguments.delta"}`},
		{"responses", "response.content_part.done", `{"type":"response.content_part.done","part":{"type":"output_text","text":"TAG","type":"function_call"}}`},
	} {
		body := strings.ReplaceAll(tc.shape, "TAG", replyTag)
		media := "application/json"
		if tc.event != "" {
			media = "text/event-stream"
			body = fmt.Sprintf("data: %s\nevent: %s\n\n", body, tc.event)
		}
		w, r := replyWriter(media)
		w.x.Protocol = tc.p
		_, err := w.WriteString(body)
		require.NoError(t, err)
		require.NoError(t, w.Finish())
		if tc.event == "error" || tc.event == "response.failed" || strings.Contains(tc.shape, `"status":"failed"`) || strings.Contains(tc.shape, `"code":500`) {
			require.Contains(t, r.Body.String(), "upstream_error")
			require.NotContains(t, r.Body.String(), replyTag)
			require.NotContains(t, r.Body.String(), replyValue)
		} else {
			require.Equal(t, body, r.Body.String())
		}
	}
}

func TestPrivacyReplyPrecommitFailure(t *testing.T) {
	router := gin.New()
	router.GET("/:mode", func(c *gin.Context) {
		dst := c.Writer
		w := NewWriter(dst)
		w.Bind(&Exchange{Protocol: "chat", values: map[string]string{replyTag: replyValue}})
		c.Writer = w
		c.Header("Content-Type", "application/json")
		c.Header("Content-Length", "92")
		if c.Param("mode") == "gzip" {
			c.Header("Content-Encoding", "gzip")
			c.Writer.Flush()
		}
		_, _ = c.Writer.WriteString(`{"private":`)
		if err := w.Finish(); err != nil && !dst.Written() {
			c.AbortWithStatus(http.StatusBadGateway)
		}
		c.Writer = dst
	})
	srv := httptest.NewServer(router)
	defer srv.Close()
	for _, mode := range []string{"gzip", "invalid"} {
		res, err := srv.Client().Get(srv.URL + "/" + mode)
		require.NoError(t, err)
		res.Body.Close()
		require.Equal(t, http.StatusBadGateway, res.StatusCode)
		require.Empty(t, res.Header.Get("Content-Encoding"))
		require.Zero(t, res.ContentLength)
	}
}

func TestPrivacyReplyCountTokens(t *testing.T) {
	for _, encoding := range []string{"identity", "gzip"} {
		w, r := replyWriter("application/json")
		w.x.Protocol = "count_tokens"
		w.Header().Set("Content-Encoding", encoding)
		body := `{"input_tokens":17,"content":[{"type":"text","text":"` + replyTag + `"}]}`
		_, err := w.WriteString(body)
		if encoding == "identity" {
			require.NoError(t, err)
			require.NoError(t, w.Finish())
			require.Equal(t, body, r.Body.String())
		} else {
			require.Error(t, err)
			require.ErrorIs(t, w.Finish(), err)
			require.Empty(t, r.Body.String())
		}
	}
}

func TestPrivacyReplyEscapedChunkBoundary(t *testing.T) {
	w, r := replyWriter("application/json")
	prefix := strings.Repeat("a", (64<<10)-1) + "雪"
	body := `{"choices":[{"message":{"content":"` + prefix + replyTag + `"}}]}`
	_, err := w.WriteString(body)
	require.NoError(t, err)
	require.NoError(t, w.Finish())
	require.True(t, utf8.Valid(r.Body.Bytes()))
	require.Equal(t, prefix+replyValue, gjson.Get(r.Body.String(), "choices.0.message.content").Str)
}

func TestPrivacyReplyExpansion(t *testing.T) {
	for _, value := range []string{strings.Repeat("a", 512), strings.Repeat("<", 512)} {
		w, r := replyWriter("application/json")
		w.x.values[replyTag] = value
		encoded, _ := json.Marshal(value)
		repeats := maxReply/(len(encoded)-2) + 1
		body := `{"choices":[{"message":{"content":"` + strings.Repeat(replyTag, repeats) + `"}}]}`
		_, err := w.WriteString(body)
		require.Error(t, err)
		require.ErrorIs(t, w.Finish(), err)
		require.Empty(t, r.Body.String())
	}
}
