package middleware

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/drain"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrivacyWebSocketDrain(t *testing.T) {
	for _, mode := range []string{"idle", "finish", "cancel", "force"} {
		t.Run(mode, func(t *testing.T) {
			gate := drain.New()
			release := make(chan struct{})
			stopped := make(chan struct{})
			router := gin.New()
			router.GET("/responses", PrivacyWebSocket(func(c *gin.Context) {
				defer close(stopped)
				c.Header("Content-Type", "text/event-stream")
				c.Writer.WriteString("data: {\"type\":\"response.created\"}\n\n")
				select {
				case <-release:
					c.Writer.WriteString("data: {\"type\":\"response.completed\"}\n\n")
				case <-c.Request.Context().Done():
				}
			}))
			srv := httptest.NewServer(gate.Wrap(router))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/responses", nil)
			require.NoError(t, err)
			defer conn.CloseNow()
			client := privacyWSClient{conn, t, ctx}
			if mode != "idle" {
				client.send(wsFixtureCreate)
				client.receive("response.created")
			}
			gate.Begin()
			switch mode {
			case "finish":
				client.send(wsFixtureCreate)
				require.EqualValues(t, 409, client.receive("error").Get("status").Int())
				close(release)
				client.receive("response.completed")
			case "cancel":
				client.send(`{"type":"response.cancel"}`)
				client.receive("response.cancelled")
			case "force":
				expired, stop := context.WithCancel(ctx)
				stop()
				require.ErrorIs(t, gate.Shutdown(expired, srv.Config), context.Canceled)
				select {
				case <-stopped:
				default:
					t.Fatal("returned before turn cancellation")
				}
				return
			}
			_, _, err = conn.Read(ctx)
			require.Equal(t, websocket.StatusServiceRestart, websocket.CloseStatus(err))
			require.NoError(t, gate.Shutdown(ctx, srv.Config))
		})
	}
}
