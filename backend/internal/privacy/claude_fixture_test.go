package privacy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Shape observed with claude_probe.py on Claude Code 2.1.280 (--bare, no tools).
// All text, metadata and token counts here are synthetic.
const claudeBareRequest = `{
  "model":"claude-sonnet-4-6",
  "messages":[{"role":"user","content":[
    {"type":"text","text":"Synthetic test: "},
    {"type":"text","text":"probe@outlook.com","cache_control":{"type":"ephemeral"}}
  ]}],
  "system":[
    {"type":"text","text":"System "},
    {"type":"text","text":"probe@","cache_control":{"type":"ephemeral"}},
    {"type":"text","text":"outlook.com","cache_control":{"type":"ephemeral"}}
  ],
  "tools":[],"metadata":{"user_id":"synthetic-private-id"},"max_tokens":2048,
  "thinking":{"type":"adaptive","display":"omitted"},
  "context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},
  "output_config":{"effort":"high"},"stream":true
}`

func TestClaudeBareMessages(t *testing.T) {
	x, err := nativeFixture(t, "messages", claudeBareRequest)
	require.NoError(t, err)
	doc := gjson.ParseBytes(x.Body)
	require.False(t, doc.Get("metadata").Exists())
	for _, raw := range []string{"probe@", "outlook.com", "synthetic-private-id"} {
		require.NotContains(t, string(x.Body), raw)
	}
	for path, want := range map[string]string{
		"system":             "System probe@outlook.com",
		"messages.0.content": "Synthetic test: probe@outlook.com",
	} {
		var text strings.Builder
		for _, block := range doc.Get(path).Array() {
			text.WriteString(block.Get("text").Str)
		}
		require.Equal(t, want, x.Restore(text.String()))
	}
	require.True(t, doc.Get("stream").Bool())
	require.Equal(t, "omitted", doc.Get("thinking.display").Str)
	require.Equal(t, "all", doc.Get("context_management.edits.0.keep").Str)
	require.Equal(t, "high", doc.Get("output_config.effort").Str)
}

func TestClaudeBareRejectUnknownControls(t *testing.T) {
	for _, value := range []string{"omitted", "clear_thinking_20251015", "all"} {
		invalid := strings.Replace(claudeBareRequest, value, "unknown", 1)
		x, err := nativeFixture(t, "messages", invalid)
		require.Error(t, err, value)
		require.Nil(t, x.Body)
	}
}
