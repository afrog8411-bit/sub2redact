package privacy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestNativeChatBlocks(t *testing.T) {
	long := strings.Repeat("橘", 20)
	for _, tc := range []struct {
		name  string
		parts []string
		want  []string
		words []string
	}{
		{
			name:  "plain and empty",
			parts: []string{"", "你好 🌱", "", "world", ""},
			want:  []string{"", "你好 🌱", "", "world", ""},
		},
		{
			name:  "mail across blocks and repeated",
			parts: []string{"📬 ", "to pro", "", "be@out", "look.com and probe@", "outlook.com.", ""},
			want:  []string{"📬 ", "to <probe@outlook.com>", "", "", " and <probe@outlook.com>", ".", ""},
		},
		{
			name:  "overlap adjacency and exact boundaries",
			parts: []string{"prefix ", "", "ab", "c", "de", "", "xy后缀", "xyab", "cde!"},
			want:  []string{"prefix ", "", "<abcde>", "", "", "", "<xy>后缀", "<xy><abcde>", "!"},
			words: []string{"abc", "cde", "xy"},
		},
		{
			name:  "unicode and escaped text",
			parts: []string{"\n\"红", "色", "苹果\" ", "🍏", "🍐"},
			want:  []string{"\n\"<红色苹果>", "", "\" ", "<🍏🍐>", ""},
			words: []string{"红色苹果", "🍏🍐"},
		},
		{
			name:  "marker shorter than source",
			parts: []string{"left " + long, "子 ", "right", " !"},
			want:  []string{"left <" + long + "子>", " ", "right", " !"},
			words: []string{long + "子"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEngine(nil)
			e.words = map[int64][]string{17: tc.words}
			var blocks []map[string]string
			for _, part := range tc.parts {
				blocks = append(blocks, map[string]string{"type": "text", "text": part})
			}
			content, err := json.Marshal(blocks)
			require.NoError(t, err)
			x, err := e.Prepare("chat", []byte(`{"model":"m","messages":[{"role":"user","content":`+string(content)+`}]}`), 17, 1)
			require.NoError(t, err)
			defer x.Close()
			got := gjson.GetBytes(x.Body, "messages.0.content").Array()
			require.Len(t, got, len(tc.parts))
			var joined strings.Builder
			for i, block := range got {
				require.Equal(t, "text", block.Get("type").Str)
				require.Equal(t, gjson.String, block.Get("text").Type)
				part := block.Get("text").Str
				joined.WriteString(part)
				for tag, value := range x.values {
					part = strings.ReplaceAll(part, tag, "<"+value+">")
				}
				require.Equal(t, tc.want[i], part, "block %d", i)
			}
			require.Equal(t, strings.Join(tc.parts, ""), x.Restore(joined.String()))
		})
	}
}

func TestNativeChatBlocksValidateBeforeJoining(t *testing.T) {
	for _, parts := range []string{
		`[]`,
		`[{"type":"text","text":""},{"type":"text","text":""}]`,
		`[{"type":"text","text":"a","te\u0078t":"b"}]`,
		`[{"type":"text","text":"a"},{"type":"text","type":"text","text":"b"}]`,
		`[{"type":"text","text":"a"},{"type":"text","text":"b","extra":true}]`,
		`[{"type":"text","text":"[[S"},{"type":"text","text":"R:bad]]"}]`,
	} {
		x, err := PrepareChat([]byte(`{"model":"m","messages":[{"role":"user","content":` + parts + `}]}`))
		require.ErrorIs(t, err, ErrUnsupported)
		require.Nil(t, x)
	}
}

func TestNativeChatBlocksSingleScan(t *testing.T) {
	var seen []string
	e := NewEngine(func(text string) ([]string, error) {
		seen = append(seen, text)
		return nil, nil
	})
	x, err := e.Prepare("chat", []byte(`{"model":"m","messages":[{"role":"user","content":[{"type":"text","te\u0078t":"\u4e2d"},{"type":"text","text":"文"}]}]}`), 1, 1)
	require.NoError(t, err)
	defer x.Close()
	require.ElementsMatch(t, []string{"m", "中文"}, seen)
	require.Equal(t, "中", gjson.GetBytes(x.Body, "messages.0.content.0.text").Str)
	require.Equal(t, "文", gjson.GetBytes(x.Body, "messages.0.content.1.text").Str)
}

func TestNativeChatBlocksGlobalBudget(t *testing.T) {
	v := gjson.Parse(`[{"type":"text","text":""},{"type":"text","text":"yes"}]`)
	for _, left := range []int{0, 5, 6} {
		n := nativeRequest{scanner: &scanner{}, nodes: maxNativeNodes - left}
		_, err := n.chatBlocks(v)
		if left == 6 {
			require.NoError(t, err)
			require.Equal(t, maxNativeNodes, n.nodes)
			require.Equal(t, 1, n.fields)
		} else {
			require.ErrorIs(t, err, ErrUnsupported)
			require.Zero(t, n.fields)
		}
	}
}

func TestNativeChatBlocksSharedLimits(t *testing.T) {
	p := &scanner{fields: 4095, x: &Exchange{values: make(map[string]string)}, tokens: make(map[string]string)}
	n := nativeRequest{scanner: p}
	blocks, err := n.chatBlocks(gjson.Parse(`[{"type":"text","text":"probe@"},{"type":"text","text":"outlook.com"}]`))
	require.NoError(t, err)
	require.Equal(t, 4096, p.fields)

	r := p.replacer()
	r.budget = 0
	_, err = blocks.mask(r)
	require.ErrorIs(t, err, ErrBlocked)

	r = p.replacer()
	r.remaining = 0
	_, err = blocks.mask(r)
	require.ErrorIs(t, err, ErrUnsupported)
}
