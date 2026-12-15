package privacy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMixedWidthCredentialLiterals(t *testing.T) {
	for _, input := range []string{
		"Authorization: Ｂｅａｒｅｒ　ＡＢＣＤ１２３４",
		"Bearer\u00a0SampleFixture34",
		"日志里是ＡＰＩ＿ＫＥＹ＝ＱＺ１２３４ＡＢＣｘｙｚ",
		"export CLIENT_SECRET='SynthExtra123456'",
		"X: Be\u200barer Syn\u2060theticValue",
		"primary_access_token: \"DemoDemoxxxx\"",
		"API\ufeff_KEY=12345\u200d6789012",
	} {
		require.True(t, hasCredentialLiteral(input))
		arg, err := json.Marshal(input)
		require.NoError(t, err)
		_, err = nativeFixture(t, "chat", `{"model":"m","messages":[{"role":"user","content":`+string(arg)+`}]}`)
		require.ErrorIs(t, err, ErrBlocked)
	}
	for _, input := range []string{
		`token_count = 123456789000`, `max_tokens: 123456789012`,
		`const apiKey = process.env.API_KEY`, `access_token = os.getenv("API_TOKEN")`,
		`{"type":"object","properties":{"password":{"type":"string"}}}`, "wordbearer isNotAValue",
	} {
		require.False(t, hasCredentialLiteral(input))
	}
}

func TestMixedWidthContactBytePositions(t *testing.T) {
	first, second := "ｄｅｖ１２＠EXAMPLE．ｏｒｇ", "proj+mix@domain.test"
	mobile1, mobile2 := "１３９　０１２３　４５６７", "+86 138-0000-0000"
	text := "演示🙂：" + first + "，" + second + "。手机：" + mobile1 + "，电话 " + mobile2
	ranges := phoneRanges(text)
	require.Len(t, ranges, 2)
	require.Equal(t, mobile1, text[ranges[0][0]:ranges[0][1]])
	require.Equal(t, mobile2, text[ranges[1][0]:ranges[1][1]])
	arg, err := json.Marshal(text)
	require.NoError(t, err)
	x, err := nativeFixture(t, "chat", `{"model":"m","messages":[{"role":"user","content":`+string(arg)+`}]}`)
	require.NoError(t, err)
	defer x.Close()
	masked := gjson.GetBytes(x.Body, "messages.0.content").Str
	for _, s := range []string{first, second, mobile1, mobile2} {
		require.NotContains(t, masked, s)
	}
	for tag, value := range x.values {
		masked = strings.ReplaceAll(masked, tag, value)
	}
	require.Equal(t, text, masked)
}
