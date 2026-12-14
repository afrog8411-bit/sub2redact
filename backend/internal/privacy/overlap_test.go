package privacy

import (
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"testing"
)

func TestPolicyOverlapAndEnum(t *testing.T) {
	e := NewEngine(nil)
	e.words = map[int64][]string{17: {"contact first", "user", "text", "function"}}
	x, err := e.Prepare("chat", []byte(`{"model":"demo","messages":[{"role":"user","content":[{"type":"text","text":"user text function contact first@outlook.com"}]}],"tools":[{"type":"function","function":{"name":"find"}}]}`), 17, 5)
	require.NoError(t, err)
	defer x.Close()
	body := gjson.ParseBytes(x.Body)
	require.NotContains(t, string(x.Body), "@outlook.com")
	require.Equal(t, "user", body.Get("messages.0.role").Str)
	require.Equal(t, "function", body.Get("tools.0.type").Str)
	require.Equal(t, "text", body.Get("messages.0.content.0.type").Str)
	require.Equal(t, "user text function contact first@outlook.com", x.Restore(body.Get("messages.0.content.0.text").Str))
}
func TestOverlappingChains(t *testing.T) {
	e := NewEngine(nil)
	e.words = map[int64][]string{17: {"abc", "cde", "efg", "xy", "aba"}}
	x, err := e.Prepare("responses", []byte(`{"model":"demo","input":"abcdefgxy ababa untouched"}`), 17, 5)
	require.NoError(t, err)
	defer x.Close()
	require.Equal(t, 3, x.Count())
	require.ElementsMatch(t, []string{"abcdefg", "xy", "ababa"}, mapsValues(x.values))
	require.Equal(t, "abcdefgxy ababa untouched", x.Restore(gjson.GetBytes(x.Body, "input").Str))
}
func mapsValues(m map[string]string) []string {
	var v []string
	for _, s := range m {
		v = append(v, s)
	}
	return v
}
