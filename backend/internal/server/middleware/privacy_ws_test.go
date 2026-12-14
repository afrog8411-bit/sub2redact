package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const wsFixtureCreate = `{"type":"response.create","model":"fixture","input":"hello","stream":false}`

type privacyWSClient struct {
	*websocket.Conn
	t   *testing.T
	ctx context.Context
}

func dialPrivacyWS(t *testing.T, path string, handlers ...gin.HandlerFunc) privacyWSClient {
	t.Helper()
	router := gin.New()
	router.GET(path, func(c *gin.Context) { c.Set("outer", true) }, PrivacyWebSocket(handlers...))
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+path, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer fixture"}}})
	require.NoError(t, err)
	t.Cleanup(func() { conn.CloseNow() })
	return privacyWSClient{conn, t, ctx}
}
func (c privacyWSClient) send(s string) {
	c.t.Helper()
	require.NoError(c.t, c.Write(c.ctx, websocket.MessageText, []byte(s)))
}
func (c privacyWSClient) receive(typ string) gjson.Result {
	c.t.Helper()
	kind, raw, err := c.Read(c.ctx)
	require.NoError(c.t, err)
	require.Equal(c.t, websocket.MessageText, kind)
	event := gjson.ParseBytes(raw)
	require.Equal(c.t, typ, event.Get("type").String(), string(raw))
	return event
}

func TestPrivacyWebSocketTurns(t *testing.T) {
	for _, path := range []string{"/responses", "/v1/responses", "/backend-api/codex/responses"} {
		t.Run(path, func(t *testing.T) {
			release := make(chan struct{})
			client := dialPrivacyWS(t, path, func(c *gin.Context) {
				assert.Equal(t, path, c.FullPath())
				assert.Equal(t, http.MethodPost, c.Request.Method)
				assert.Empty(t, c.Keys)
				assert.False(t, c.IsWebsocket())
				assert.Equal(t, "Bearer fixture", c.GetHeader("Authorization"))
				assert.Equal(t, "application/json", c.ContentType())
				assert.Equal(t, "text/event-stream", c.GetHeader("Accept"))
				c.Set("authenticated", true)
				c.Request.Header.Del("Authorization")
			}, func(c *gin.Context) {
				assert.True(t, c.GetBool("authenticated"))
				b, err := io.ReadAll(c.Request.Body)
				assert.NoError(t, err)
				assert.Equal(t, int64(len(b)), c.Request.ContentLength)
				assert.JSONEq(t, `{"model":"fixture","input":"hello","stream":true}`, string(b))
				c.Header("Content-Type", "text/event-stream; charset=utf-8")
				c.Writer.WriteString(": ping\r\n\r\nevent: response.created\r\nda")
				c.Writer.WriteString("ta: {\"type\":\r\ndata: \"response.created\"}\r\n\r\n")
				c.Writer.Flush()
				select {
				case <-release:
				case <-c.Request.Context().Done():
					return
				}
				c.Writer.WriteString("data: {\"type\":\"response.completed\"}\n\ndata: [DONE]\n\n")
			})
			for range 2 {
				client.send(wsFixtureCreate)
				client.receive("response.created")
				select {
				case release <- struct{}{}:
				case <-client.ctx.Done():
					t.Fatal("relay blocked")
				}
				client.receive("response.completed")
			}
		})
	}
}

func TestPrivacyWebSocketCancelAndDisconnect(t *testing.T) {
	stopped := make(chan struct{}, 2)
	client := dialPrivacyWS(t, "/responses", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Writer.WriteString("data: {\"type\":\"response.created\"}\n\n")
		<-c.Request.Context().Done()
		stopped <- struct{}{}
	})
	client.send(wsFixtureCreate)
	client.receive("response.created")
	client.send(wsFixtureCreate)
	require.EqualValues(t, 409, client.receive("error").Get("status").Int())
	client.send(`{"type":"response.cancel"}`)
	client.receive("response.cancelled")
	client.send(wsFixtureCreate)
	client.receive("response.created")
	client.CloseNow()
	for range 2 {
		select {
		case <-stopped:
		case <-client.ctx.Done():
			t.Fatal("relay not cancelled")
		}
	}
}

func TestPrivacyWebSocketRejects(t *testing.T) {
	client := dialPrivacyWS(t, "/responses", func(c *gin.Context) { c.JSON(403, gin.H{"error": "private"}) })
	for _, input := range []string{`{`, `{"type":"response.append"}`, `{"type":"response.create","input":[],"previous_response_id":"private"}`, `{"type":"response.create","input":"private","conversation":"x"}`, `{"type":"response.create","input":"private","input":"a"}`} {
		client.send(input)
		e := client.receive("error")
		require.EqualValues(t, 422, e.Get("status").Int())
		require.NotContains(t, e.Raw, "private")
	}
	client.send(wsFixtureCreate)
	e := client.receive("error")
	require.EqualValues(t, 403, e.Get("status").Int())
	require.NotContains(t, e.Raw, "private")
}

func TestPrivacyWebSocketStreamLimit(t *testing.T) {
	w := &privacyWSTurn{ctx: t.Context(), status: 200, header: http.Header{"Content-Type": {"text/event-stream"}}}
	_, err := w.Write(make([]byte, privacyWSMaxEvent+1))
	require.ErrorIs(t, err, errPrivacyWSStream)
	require.Empty(t, w.line)
}

func TestPrivacyWebSocketBadStream(t *testing.T) {
	for _, data := range []string{`{"type":"error","message":"private"}`, `{"type":"response.created","text":"private"`, `[DONE]`} {
		client := dialPrivacyWS(t, "/responses", func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			c.Writer.WriteString("data: " + data + "\n\n")
		})
		client.send(wsFixtureCreate)
		e := client.receive("error")
		require.EqualValues(t, 502, e.Get("status").Int())
		require.NotContains(t, e.Raw, "private")
	}
}
