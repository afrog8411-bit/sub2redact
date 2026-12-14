package privacy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Reduced from the first POST seen by tools/privacy-proof/codex_probe.py
// with codex-cli 0.172.0. All identifiers, descriptions and text are synthetic.
const codexFixture = `{
 "model":"gpt-5.4","stream":true,
 "input":[
  {"type":"message","id":"omit-developer","role":"developer","content":[{"type":"input_text","text":"sample"}]},
  {"type":"message","id":"omit-user","role":"user","content":[{"type":"input_text","text":"probe@outlook.com"}]}
 ],
 "tools":[
  {"type":"function","name":"lookup","description":"Lookup","strict":false,"parameters":{"type":"object","properties":{},"required":[],"additionalProperties":false}},
  {"type":"namespace","name":"notes","description":"probe@outlook.com","tools":[
   {"type":"function","name":"find","description":"Find note","strict":false,"parameters":{"type":"object","properties":{"target":{"type":"string","description":"probe@outlook.com"}},"required":["target"],"additionalProperties":false}}
  ]}
 ],
 "tool_choice":"auto","parallel_tool_calls":true,"reasoning":{"summary":"auto"},
 "store":false,"include":["reasoning.encrypted_content"],"prompt_cache_key":"omit-cache",
 "client_metadata":{"turn_id":"omit-turn","thread_id":"omit-thread","root_turn_id":"omit-root","x-codex-turn-metadata":"omit-meta","x-codex-installation-id":"omit-install","session_id":"omit-session","x-codex-window-id":"omit-window"}
}`

func TestCodexFixture(t *testing.T) {
	engine := NewEngine(nil)
	x, err := engine.Prepare("responses", []byte(codexFixture), 1, 1)
	require.NoError(t, err)
	defer x.Close()
	require.NotContains(t, string(x.Body), "omit-")
	require.NotContains(t, string(x.Body), "probe@")
	doc := gjson.ParseBytes(x.Body)
	require.Equal(t, "namespace", doc.Get("tools.1.type").Str)
	for _, path := range []string{"input.1.content.0.text", "tools.1.description", "tools.1.tools.0.parameters.properties.target.description"} {
		require.Equal(t, "probe@outlook.com", x.Restore(doc.Get(path).Str), path)
	}
	for _, bad := range []string{
		strings.Replace(codexFixture, `"function","name":"find"`, `"web_search","name":"find"`, 1),
		strings.Replace(codexFixture, `"message","id":"omit-user"`, `"item_reference","id":"omit-user"`, 1),
		strings.Replace(codexFixture, `"id":"omit-user"`, `"id":{}`, 1),
	} {
		_, err = engine.Prepare("responses", []byte(bad), 1, 1)
		require.Error(t, err)
	}
}
