package privacy

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func nativeFixture(t *testing.T, protocol, body string) (*Exchange, error) {
	t.Helper()
	x := &Exchange{values: make(map[string]string)}
	t.Cleanup(x.Close)
	p := scanner{x: x, tokens: make(map[string]string)}
	err := p.native(protocol, []byte(body))
	return x, err
}

func TestNativeResponses(t *testing.T) {
	x, err := nativeFixture(t, "responses", `{"model":"gpt-5","instructions":"probe@outlook.com","input":[
 {"type":"message","role":"user","content":[{"type":"input_text","text":"probe@"},{"type":"input_text","text":"outlook.com"}]},
 {"type":"function_call","call_id":"call_a","name":"find","arguments":"{\"query\":\"probe\\u0040outlook.com\"}"},
 {"type":"function_call_output","call_id":"call_a","output":"probe@outlook.com"}],
 "tools":[{"type":"function","name":"find","description":"probe@outlook.com","parameters":{"type":"object","properties":{"query":{"type":"string","description":"probe@outlook.com"}}},"strict":false}],
 "stream":true,"store":false,"parallel_tool_calls":true,"reasoning":{"effort":"high"},"tool_choice":"auto"}`)
	require.NoError(t, err)
	require.NotContains(t, string(x.Body), "outlook")
	doc := gjson.ParseBytes(x.Body)
	token := doc.Get("instructions").Str
	require.Equal(t, "probe@outlook.com", x.Restore(token))
	require.Equal(t, token, gjson.Get(doc.Get("input.1.arguments").Str, "query").Str)
	require.Equal(t, token, doc.Get("input.0.content.0.text").Str)
	require.Equal(t, token, doc.Get("tools.0.parameters.properties.query.description").Str)
	require.Equal(t, "call_a", doc.Get("input.2.call_id").Str)
}

func TestNativeMessages(t *testing.T) {
	x, err := nativeFixture(t, "messages", `{"model":"claude-sonnet-4-5","max_tokens":100,"system":[{"type":"text","text":"order_id=13800138000","cache_control":{"type":"ephemeral"}}],"messages":[
 {"role":"user","content":"probe@outlook.com"},
 {"role":"assistant","content":[{"type":"tool_use","id":"toolu_x","name":"find","input":{"args":["probe@outlook.com",42,true,null]}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_x","content":[{"type":"text","text":"电话：13800138000"}],"is_error":false}]}],
 "tools":[{"name":"find","input_schema":{"type":"object","properties":{"args":{"type":"array"}}},"description":"probe@outlook.com"}]}`)
	require.NoError(t, err)
	require.NotContains(t, string(x.Body), "outlook")
	require.NotContains(t, string(x.Body), "13800138000")
	doc := gjson.ParseBytes(x.Body)
	require.Equal(t, "probe@outlook.com", x.Restore(doc.Get("messages.1.content.0.input.args.0").Str))
	require.Equal(t, "ephemeral", doc.Get("system.0.cache_control.type").Str)
	require.Equal(t, "42", doc.Get("messages.1.content.0.input.args.1").Raw)
}

func TestNativeReject(t *testing.T) {
	for _, fields := range []string{
		`"input":"x","previous_response_id":"resp_x"`, `"input":"x","conversation":"conv_x"`, `"input":"x","store":true`, `"input":"x","metadata":{"name":"test"}`, `"input":"x","tools":[{"type":"web_search"}]`,
		`"input":[{"type":"item_reference","id":"msg_x"}]`, `"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:"}]}]`,
		`"input":[{"type":"function_call","call_id":"c","name":"f","arguments":"{\"x\":1,\"x\":2}"}]`,
		`"input":"x","tools":[{"type":"function","name":"f","parameters":{"probe@outlook.com":1}}]`, `"input":"x","stream":"true"`, `"input":"x","input":"y"`,
	} {
		x, err := nativeFixture(t, "responses", `{"model":"m",`+fields+`}`)
		require.Error(t, err, fields)
		require.Nil(t, x.Body)
	}
	for _, block := range []string{`{"type":"image"}`, `{"type":"tool_result","tool_use_id":"x","content":[{"type":"document"}]}`, `{"type":"text","text":"x","cache_control":{"type":"ephemeral","extra":true}}`, `{"type":"text","text":"[[SR:bad]]"}`} {
		_, err := nativeFixture(t, "messages", `{"model":"m","max_tokens":42,"messages":[{"role":"user","content":[`+block+`]}]}`)
		require.Error(t, err, block)
	}
	_, err := nativeFixture(t, "responses", `{"model":"m","input":"API_KEY=sk-`+strings.Repeat("Sample12", 5)+`"}`)
	require.ErrorIs(t, err, ErrBlocked)
}

func TestNativeSplitText(t *testing.T) {
	x, err := nativeFixture(t, "responses", `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"Email: probe@"},{"type":"input_text","text":"outlook.com"}]}]}`)
	require.NoError(t, err)
	doc := gjson.ParseBytes(x.Body)
	require.Equal(t, "false", doc.Get("store").Raw)
	require.Equal(t, int64(1), doc.Get("input.0.content.#").Int())
	require.NotContains(t, string(x.Body), "probe@")
	require.Equal(t, "Email: probe@outlook.com", x.Restore(doc.Get("input.0.content.0.text").Str))
}

func TestNativeChatTools(t *testing.T) {
	x, err := nativeFixture(t, "chat", `{"model":"gpt-5","messages":[
 {"role":"developer","content":"probe@outlook.com"},{"role":"user","content":[{"type":"text","text":"probe@outlook.com"}]},
 {"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"find","arguments":"{\"email\":\"probe\\u0040outlook.com\"}"}}]},
 {"role":"tool","tool_call_id":"call_1","content":"probe@outlook.com"}],
 "tools":[{"type":"function","function":{"name":"find","description":"probe@outlook.com","parameters":{"type":"object","properties":{"email":{"type":"string","description":"probe@outlook.com"}}},"strict":true}}],
 "tool_choice":{"type":"function","function":{"name":"find"}},"stream":true,"stream_options":{"include_usage":true},"max_completion_tokens":300,"parallel_tool_calls":true,"temperature":0}`)
	require.NoError(t, err)
	doc := gjson.ParseBytes(x.Body)
	require.NotContains(t, string(x.Body), "outlook")
	token := doc.Get("messages.0.content").Str
	require.Equal(t, "probe@outlook.com", x.Restore(token))
	require.Equal(t, token, gjson.Get(doc.Get("messages.2.tool_calls.0.function.arguments").Str, "email").Str)
	require.Equal(t, token, doc.Get("messages.3.content").Str)
	require.Equal(t, "call_1", doc.Get("messages.3.tool_call_id").Str)
	require.True(t, doc.Get("stream_options.include_usage").Bool())
	require.Equal(t, "null", doc.Get("messages.2.content").Raw)
}

func TestNativeChatReject(t *testing.T) {
	for _, msg := range []string{`{"role":"user","content":"x","tool_calls":[]}`, `{"role":"assistant","content":null}`, `{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"not JSON"}}]}`, `{"role":"tool","content":"x"}`, `{"role":"tool","tool_call_id":"id","content":[{"type":"image_url"}]}`} {
		x, err := nativeFixture(t, "chat", `{"model":"m","messages":[`+msg+`],"tool_choice":"auto"}`)
		require.Error(t, err, msg)
		require.Nil(t, x.Body)
	}
}

func TestNativeCLIFields(t *testing.T) {
	for proto, body := range map[string]string{
		"messages":  `{"model":"m","messages":[{"role":"user","content":"probe@outlook.com"}],"metadata":{"user_id":"private"},"max_tokens":1024,"output_config":{"effort":"high"}}`,
		"responses": `{"model":"gpt-5-codex","input":"probe@outlook.com","prompt_cache_key":"private","client_metadata":{"x-codex-turn-metadata":"private"},"include":["reasoning.encrypted_content"],"text":{"verbosity":"low"}}`,
	} {
		x, err := nativeFixture(t, proto, body)
		require.NoError(t, err, proto)
		require.NotContains(t, string(x.Body), "private")
		require.NotContains(t, string(x.Body), "outlook")
		require.NotContains(t, string(x.Body), "metadata")
	}
}

func TestNativeChatTextShape(t *testing.T) {
	x, err := nativeFixture(t, "chat", `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"probe@"},{"type":"text","text":"outlook.com"}]}],"tool_choice":"auto"}`)
	require.NoError(t, err)
	content := gjson.GetBytes(x.Body, "messages.0.content")
	require.True(t, content.IsArray())
	require.Equal(t, "probe@outlook.com", x.Restore(content.Get("0.text").Str))
	require.NotContains(t, string(x.Body), "outlook")
}

func TestPrivacyToolReplay(t *testing.T) {
	const email = "replay@outlook.com"
	for _, tc := range []struct{ protocol, first, history, markerPath string }{
		{"chat", `{"model":"fixture","messages":[{"role":"user","content":"%s"}]}`, `{"model":"fixture","messages":[{"role":"user","content":"%s"},{"role":"assistant","tool_calls":[{"id":"call_a","type":"function","function":{"name":"find","arguments":"{\"email\":\"%s\"}"}}]},{"role":"tool","tool_call_id":"call_a","content":"done"}]}`, "messages.0.content"},
		{"responses", `{"model":"fixture","input":"%s"}`, `{"model":"fixture","input":[{"role":"user","content":"%s"},{"type":"function_call","call_id":"call_a","name":"find","arguments":"{\"email\":\"%s\"}"},{"type":"function_call_output","call_id":"call_a","output":"done"}]}`, "input"},
		{"messages", `{"model":"fixture","max_tokens":10,"messages":[{"role":"user","content":"%s"}]}`, `{"model":"fixture","max_tokens":10,"messages":[{"role":"user","content":"%s"},{"role":"assistant","content":[{"type":"tool_use","id":"call_a","name":"find","input":{"email":"%s"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_a","content":"done"}]}]}`, "messages.0.content"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			e := NewEngine(nil)
			x, err := e.Prepare(tc.protocol, []byte(fmt.Sprintf(tc.first, email)), 3, 1)
			require.NoError(t, err)
			token := gjson.GetBytes(x.Body, tc.markerPath).Str
			require.Equal(t, email, x.Restore(token))
			x.Close()
			history := []byte(fmt.Sprintf(tc.history, email, token))
			x, err = e.Prepare(tc.protocol, history, 3, 1)
			require.NoError(t, err)
			require.NotContains(t, string(x.Body), email)
			require.Equal(t, 2, strings.Count(string(x.Body), token))
			x.Close()
			_, err = e.Prepare(tc.protocol, history, 3, 2)
			require.ErrorIs(t, err, ErrUnsupported)
			_, err = e.Prepare(tc.protocol, []byte(fmt.Sprintf(tc.history, "plain history", token)), 3, 1)
			require.ErrorIs(t, err, ErrUnsupported)
			_, err = e.Prepare(tc.protocol, []byte(fmt.Sprintf(tc.first, token)), 3, 1)
			require.ErrorIs(t, err, ErrUnsupported)
		})
	}
}
func TestCodexToolHistoryItemIDs(t *testing.T) {
	const body = `{"model":"demo","input":[{"id":"item@outlook.com","type":"function_call","call_id":"call_123","name":"update_plan","arguments":"{}"},{"id":"out@outlook.com","type":"function_call_output","call_id":"call_123","output":"plan@outlook.com"}]}`
	x, err := nativeFixture(t, "responses", body)
	require.NoError(t, err)
	for i := range 2 {
		item := gjson.GetBytes(x.Body, fmt.Sprintf("input.%d", i))
		require.False(t, item.Get("id").Exists())
		require.Equal(t, "call_123", item.Get("call_id").Str)
	}
	require.NotContains(t, string(x.Body), "outlook.com")
	require.Equal(t, "plan@outlook.com", x.Restore(gjson.GetBytes(x.Body, "input.1.output").Str))
	for _, id := range []string{"item@outlook.com", "out@outlook.com"} {
		_, err = nativeFixture(t, "responses", strings.Replace(body, `"`+id+`"`, `{}`, 1))
		require.ErrorIs(t, err, ErrUnsupported)
	}
}
