package privacy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrivacyCountTokensUsesMessagesScope(t *testing.T) {
	engine := NewEngine(nil)
	const fields = `"model":"claude-sonnet-4-5",
		"metadata":{"user_id":"request-metadata@example.com"},
		"system":[{"type":"text","text":"probe@outlook.com","cache_control":{"type":"ephemeral","ttl":"5m"}}],
		"messages":[
			{"role":"user","content":[{"type":"text","text":"probe@"},{"type":"text","text":"outlook.com"}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_a","name":"find","input":{"email":"probe\u0040outlook.com"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_a","content":"probe@outlook.com"}]}],
		"tools":[{"name":"find","description":"probe@outlook.com","input_schema":{"type":"object","properties":{"email":{"type":"string","description":"probe@outlook.com"}}}}],
		"tool_choice":{"type":"auto","disable_parallel_tool_use":true},
		"thinking":{"type":"enabled","budget_tokens":1024},
		"output_config":{"effort":"high"},
		"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},
		"cache_control":{"type":"ephemeral"}`
	body := []byte("{" + fields + "}")
	create, err := engine.PreparePolicy("messages", []byte(`{"max_tokens":2048,`+fields+"}"), 17, 11, "standard", 2)
	require.NoError(t, err)
	defer create.Close()
	count, err := engine.PreparePolicy("count_tokens", body, 17, 11, "standard", 2)
	require.NoError(t, err)
	defer count.Close()
	require.NotContains(t, string(count.Body), "outlook.com")
	require.NotContains(t, string(count.Body), "max_tokens")
	require.False(t, gjson.GetBytes(count.Body, "metadata").Exists())
	require.Equal(t, 1, count.Count())
	doc := gjson.ParseBytes(count.Body)
	token := gjson.GetBytes(create.Body, "system.0.text").Str
	for _, path := range []string{"system.0.text", "messages.0.content.0.text", "messages.1.content.0.input.email", "messages.2.content.0.content", "tools.0.description", "tools.0.input_schema.properties.email.description"} {
		require.Equal(t, token, doc.Get(path).Str, path)
	}
	for _, path := range []string{"model", "system.0.cache_control.ttl", "messages.1.content.0.id", "messages.2.content.0.tool_use_id", "tool_choice.disable_parallel_tool_use", "thinking.budget_tokens", "output_config.effort", "context_management.edits.0.keep", "cache_control.type"} {
		require.Equal(t, gjson.GetBytes(body, path).Raw, doc.Get(path).Raw, path)
	}
	history := []byte(strings.Replace(string(body), `probe\u0040outlook.com`, token, 1))
	require.NotEqual(t, body, history)
	replayed, err := engine.PreparePolicy("count_tokens", history, 17, 11, "standard", 2)
	require.NoError(t, err)
	defer replayed.Close()
	require.JSONEq(t, string(count.Body), string(replayed.Body))
	for _, scope := range [][3]int64{{17, 12, 2}, {18, 11, 2}, {17, 11, 3}} {
		_, err := engine.PreparePolicy("count_tokens", history, scope[0], scope[1], "standard", scope[2])
		require.ErrorIs(t, err, ErrUnsupported, "foreign marker scope %v", scope)
	}
	_, err = engine.Prepare("messages", body, 17, 11)
	require.ErrorIs(t, err, ErrUnsupported, "counting must not relax Messages requirements")
}

func TestPrivacyCountTokensClosedEnvelope(t *testing.T) {
	const message = `"messages":[{"role":"user","content":"hello"}]`
	for _, fields := range []string{
		`"model":"fixture"`, message, `"model":"fixture","messages":[]`,
		`"model":"fixture","messages":[{"role":"user","content":[{"type":"image","source":{"data":"x"}}]}]`,
		`"model":"fixture","messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"private","signature":"signed"}]}]`,
		`"model":"fixture","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"document"}]}]}]`,
		`"model":"fixture","model":"fixture",` + message,
		`"model":"fixture","stream":true,` + message,
		`"model":"fixture","max_tokens":42,` + message,
		`"model":"fixture","temperature":0.5,` + message,
		`"model":"fixture","metadata":{"user_id":true},` + message,
		`"model":"fixture","metadata":{"unknown":"x"},` + message,
		`"model":"fixture","system":[{"type":"text","text":"ok","extra":true}],` + message,
		`"model":"fixture","tools":[{"name":"f","input_schema":{"x":1,"x":2}}],` + message,
		`"model":"fixture","tool_choice":{"type":"unknown"},` + message,
		`"model":"fixture","previous_response_id":"hidden",` + message,
		`"model":"fixture","unknown":"unknown",` + message,
	} {
		x, err := nativeFixture(t, "count_tokens", "{"+fields+"}")
		require.ErrorIs(t, err, ErrUnsupported, fields)
		require.Nil(t, x.Body)
	}
	for _, fields := range []string{
		`"system":"API_KEY=sk-` + strings.Repeat("xy7q29Qz", 5) + `",` + message,
		`"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"toolu_x","name":"f","input":{"password":"credential"}}]}]`,
	} {
		x, err := nativeFixture(t, "count_tokens", `{"model":"fixture",`+fields+"}")
		require.ErrorIs(t, err, ErrBlocked)
		require.Nil(t, x.Body)
	}
}
