package privacy

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestClaudeCache(t *testing.T) {
	const blocks = `[{"type":"text","text":"中文 probe@","cache_control":{"type":"ephemeral","ttl":"1h"}},
		{"type":"text","text":"outlook."},
		{"type":"text","text":"com end","cache_control":{"type":"ephemeral","ttl":"5m"}},
		{"type":"text","text":" tail"}]`
	for _, protocol := range []string{"messages", "count_tokens"} {
		prefix := `{"model":"m",`
		if protocol == "messages" {
			prefix += `"max_tokens":100,`
		}
		body := prefix + `"system":` + blocks + `,"messages":[{"role":"user","content":` + blocks + `}]}`
		x, err := nativeFixture(t, protocol, body)
		require.NoError(t, err)
		for _, path := range []string{"system", "messages.0.content"} {
			got := gjson.GetBytes(x.Body, path).Array()
			require.Len(t, got, 4)
			for i, block := range gjson.Parse(blocks).Array() {
				require.Equal(t, block.Get("cache_control").Value(), got[i].Get("cache_control").Value())
			}
			first := got[0].Get("text").Str
			require.Contains(t, first, markerStart)
			require.Equal(t, "中文 probe@outlook.com", x.Restore(first))
			require.Empty(t, got[1].Get("text").Str)
			require.Equal(t, " end", got[2].Get("text").Str)
			require.Equal(t, " tail", got[3].Get("text").Str)
		}
		x, err = nativeFixture(t, protocol, prefix+`"messages":[{"role":"user","content":[
			{"type":"text","text":"Authorization: Bea","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"rer abcdefghijklmnopqrstuvwxyz"}]}]}`)
		require.ErrorIs(t, err, ErrBlocked)
		require.Nil(t, x.Body)
	}
}

func TestClaudeCacheTools(t *testing.T) {
	x, err := nativeFixture(t, "messages", `{"model":"m","max_tokens":100,"messages":[{"role":"user","content":[
		{"type":"text","text":"before","cache_control":{"type":"ephemeral"}},
		{"type":"tool_result","tool_use_id":"toolu_x","content":[
			{"type":"text","text":"probe@","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"outlook.com"}]},
		{"type":"text","text":"after probe@outlook.com"}]}]}`)
	require.NoError(t, err)
	got := gjson.GetBytes(x.Body, "messages.0.content")
	require.Equal(t, "before", got.Get("0.text").Str)
	require.Equal(t, "ephemeral", got.Get("0.cache_control.type").Str)
	require.Equal(t, "ephemeral", got.Get("1.content.0.cache_control.type").Str)
	token := got.Get("1.content.0.text").Str
	require.Contains(t, token, markerStart)
	require.Equal(t, "probe@outlook.com", x.Restore(token))
	require.Equal(t, "after "+token, got.Get("2.text").Str)
	require.NotContains(t, string(x.Body), "outlook.com")
}
