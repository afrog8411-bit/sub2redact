package privacy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyInputTokensScope(t *testing.T) {
	const body = `{"model":"gpt-4.1","instructions":"probe@outlook.com",
		"input":[{"type":"message","role":"developer","content":"probe@outlook.com"},
			{"role":"user","content":[{"type":"input_text","text":"probe@"},{"type":"input_text","text":"outlook.com"}]},
			{"type":"message","role":"assistant","content":[{"type":"output_text","text":"probe@outlook.com"}]},
			{"type":"function_call","call_id":"call_x","name":"find","arguments":"{\"query\":\"probe\\u0040outlook.com\"}"},
			{"type":"function_call_output","call_id":"call_x","output":"probe@outlook.com"}],
		"tools":[{"type":"function","name":"find","description":"probe@outlook.com","parameters":{"type":"object","properties":{"query":{"type":"string","description":"probe@outlook.com"}}},"strict":false},
			{"type":"namespace","name":"local","tools":[{"type":"function","name":"check","description":"probe@outlook.com"}]}],
		"tool_choice":{"type":"function","name":"find"}}`
	engine := NewEngine(nil)
	create, err := engine.Prepare("responses", []byte(body), 17, 11)
	require.NoError(t, err)
	defer create.Close()
	count, err := engine.Prepare("input_tokens", []byte(body), 17, 11)
	require.NoError(t, err)
	defer count.Close()
	require.NotContains(t, string(count.Body), "outlook.com")
	require.Equal(t, 1, count.Count())
	doc := gjson.ParseBytes(count.Body)
	require.False(t, doc.Get("store").Exists(), "the count endpoint cannot receive generation options")
	token := gjson.GetBytes(create.Body, "instructions").Str
	require.Contains(t, token, "{{EMAIL_")
	for _, field := range []string{"instructions", "input.0.content", "input.1.content.0.text", "input.2.content.0.text", "input.4.output", "tools.0.description", "tools.0.parameters.properties.query.description", "tools.1.tools.0.description"} {
		require.Equal(t, token, doc.Get(field).Str, field)
	}
	require.Equal(t, token, gjson.Get(doc.Get("input.3.arguments").Str, "query").Str)
	for _, field := range []string{"model", "input.0.role", "input.3.call_id", "input.4.call_id", "tools.0.strict", "tool_choice.name"} {
		require.Equal(t, gjson.Get(body, field).Raw, doc.Get(field).Raw, field)
	}
	history := strings.Replace(body, `probe\\u0040outlook.com`, token, 1)
	require.NotEqual(t, body, history)
	replayed, err := engine.Prepare("input_tokens", []byte(history), 17, 11)
	require.NoError(t, err)
	defer replayed.Close()
	require.JSONEq(t, string(count.Body), string(replayed.Body))
	_, err = engine.Prepare("input_tokens", []byte(history), 17, 12)
	require.ErrorIs(t, err, ErrUnsupported)
}

func TestPrivacyInputTokensClosedEnvelope(t *testing.T) {
	const base = `"model":"gpt-4.1",`
	for _, part := range []string{
		`"model":"gpt-4.1"`, `"input":"ok"`, base + `"input":null`, base + `"input":[]`,
		base + `"input":"ok","input":"other"`, base + `"input":"ok","instructions":{}`,
		base + `"input":"ok","store":false`, base + `"input":"ok","stream":false`,
		base + `"input":"ok","max_output_tokens":1`, base + `"input":"ok","reasoning":{"effort":"high"}`,
		base + `"input":"ok","previous_response_id":"resp_x"`, base + `"input":"ok","conversation":"conv_x"`,
		base + `"input":"ok","include":["reasoning.encrypted_content"]`, base + `"input":"ok","metadata":{"user_id":"private"}`,
		base + `"input":"ok","tool_choice":{"type":"web_search"}`, base + `"input":"ok","tools":[{"type":"web_search"}]`,
		base + `"input":[{"type":"item_reference","id":"msg_x"}]`,
		base + `"input":[{"type":"reasoning","encrypted_content":"ciphertext"}]`,
		base + `"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:"}]}]`,
		base + `"input":[{"type":"function_call","call_id":"call_x","name":"f","arguments":"{\"k\":1,\"k\":2}"}]`,
	} {
		x, err := nativeFixture(t, "input_tokens", "{"+part+"}")
		require.ErrorIs(t, err, ErrUnsupported, part)
		require.Nil(t, x.Body)
	}
	for _, part := range []string{
		`"input":"API_KEY=sk-` + strings.Repeat("xy7q29Qz", 5) + `"`,
		`"input":[{"type":"function_call","call_id":"call_x","name":"f","arguments":"{\"password\":\"secret\"}"}]`,
	} {
		x, err := nativeFixture(t, "input_tokens", "{"+base+part+"}")
		require.ErrorIs(t, err, ErrBlocked)
		require.Nil(t, x.Body)
	}
}
