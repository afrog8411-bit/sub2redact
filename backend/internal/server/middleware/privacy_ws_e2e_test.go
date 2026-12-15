package middleware

import (
	"encoding/json"
	"fmt"
	"io"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyWebSocketE2E(t *testing.T) {
	for _, path := range []string{"/responses", "/v1/responses", "/backend-api/codex/responses"} {
		t.Run(path, func(t *testing.T) {
			addresses := []string{"probe.first@outlook.com", "probe.second@outlook.com"}
			// Echo only what is available to the downstream relay. The visible delta
			// spans two events and the same token also appears in an opaque ID.
			turn := 0
			client := dialPrivacyWS(t, path, PrivacyResponse(), PrivacyRequest(), func(c *gin.Context) {
				body, err := io.ReadAll(c.Request.Body)
				assert.NoError(t, err)
				assert.Equal(t, body, c.MustGet(gin.BodyBytesKey))
				retry, err := c.Request.GetBody()
				if !assert.NoError(t, err) {
					return
				}
				defer retry.Close()
				replay, err := io.ReadAll(retry)
				assert.NoError(t, err)
				assert.Equal(t, body, replay)
				assert.NotContains(t, string(body), "@outlook.com")
				input := gjson.GetBytes(body, "input").Array()
				turn++
				if !assert.Len(t, input, turn*2-1) {
					return
				}
				for _, item := range input {
					assert.Regexp(t, `^\{\{EMAIL_[a-z2-7]{8}\}\}$`, item.Get("content").Str)
				}
				token := input[len(input)-1].Get("content").Str
				c.Header("Content-Type", "text/event-stream")
				for i, part := range []string{token[:len(token)/2], token[len(token)/2:]} {
					fmt.Fprintf(c.Writer, "data: {\"type\":\"response.output_text.delta\",\"sequence_number\":%d,\"delta\":%q}\n\n", i, part)
					c.Writer.Flush()
				}
				fmt.Fprintf(c.Writer, `data: {"type":"response.completed","response":{"id":%q,"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}]}}`+"\n\n", token, token)
			})
			var history []gin.H
			for _, address := range addresses {
				history = append(history, gin.H{"role": "user", "content": address})
				frame, err := json.Marshal(gin.H{"type": "response.create", "model": "fixture", "input": history})
				require.NoError(t, err)
				client.send(string(frame))
				var visible string
				for i := range 2 {
					delta := client.receive("response.output_text.delta")
					require.EqualValues(t, i, delta.Get("sequence_number").Int())
					visible += delta.Get("delta").Str
				}
				require.Equal(t, address, visible)
				response := client.receive("response.completed").Get("response")
				require.Equal(t, address, response.Get("output.0.content.0.text").Str)
				require.Regexp(t, emailMarkerPattern, response.Get("id").Str)
				history = append(history, gin.H{"role": "assistant", "content": visible})
			}
		})
	}
}
