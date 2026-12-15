package privacy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivacyInboundStreamError(t *testing.T) {
	const needle = "fixture-error-customer@example.invalid"
	for _, tc := range []struct{ protocol, frame string }{
		{"chat", `data: {"error":{"message":"CANARY","type":"relay_error"}}`},
		{"responses", "event: response.failed\n" + `data: {"type":"response.failed","response":{"status":"failed","error":{"message":"CANARY"}}}`},
		{"responses", `data: {"type":"error","message":"CANARY","code":"request_failed"}`},
		{"messages", "event: error\n" + `data: {"type":"error","error":{"type":"api_error","message":"CANARY"}}`},
		{"chat", `data: {"choices":[{"index":0,"finish_reason":"error","delta":{"content":"CANARY"}}]}`},
	} {
		w, res := replyWriter("text/event-stream")
		w.Bind(&Exchange{Protocol: tc.protocol})
		body := strings.ReplaceAll(tc.frame, "CANARY", needle) + "\n\n"
		for _, b := range []byte(body) {
			_, err := w.Write([]byte{b})
			require.NoError(t, err)
		}
		require.NoError(t, w.Finish())
		require.NotContains(t, res.Body.String(), needle)
		require.Contains(t, res.Body.String(), "upstream_error")
	}
}

func TestPrivacyNoReplayedBodyOnUpstreamError(t *testing.T) {
	w, r := replyWriter("text/plain")
	w.WriteHeader(429)
	w.Header().Set("Content-Length", "67")
	w.Header().Set("Retry-After", "5")
	w.GuardUpstreamFailure(func() bool { return true })
	for _, chunk := range []string{"provider said", "synthetic-private"} {
		_, err := w.WriteString(chunk)
		require.NoError(t, err)
	}
	require.NoError(t, w.Finish())
	require.Equal(t, 429, r.Code)
	require.Equal(t, "5", r.Header().Get("Retry-After"))
	require.Empty(t, r.Header().Get("Content-Length"))
	require.NotContains(t, r.Body.String(), "synthetic-private")
	require.JSONEq(t, `{"error":{"type":"upstream_error","message":"Upstream request failed"}}`, r.Body.String())
}
