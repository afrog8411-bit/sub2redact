package privacy

import (
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"testing"
)

func TestLocalContactRules(t *testing.T) {
	for _, tc := range []struct{ prefix, value, suffix string }{{"姓名：", "陈晓雨", "，请签收"}, {"经办：", "欧阳知秋", "。"}, {"联系邮箱 ", "ops+cn@example.org", "。"}, {"联系电话 ", "186 1234 9876", "。"}, {"寄到", "浙江省杭州市西湖区新竹路17号3幢101室", "。"}} {
		text := tc.prefix + tc.value + tc.suffix
		b, _ := json.Marshal(map[string]string{"model": "fixture", "input": text})
		x, err := NewEngine(nil).Prepare("responses", b, 1, 1)
		require.NoError(t, err)
		wire := gjson.GetBytes(x.Body, "input").Str
		require.NotContains(t, wire, tc.value)
		require.Equal(t, text, x.Restore(wire))
		x.Close()
	}
}
func TestFinancialContextIsBlocked(t *testing.T) {
	d := guardDetector(func(s string) []magpie.Span { return []magpie.Span{{Start: 0, End: len(s), Label: "payment_card"}} })
	_, err := d("银行卡号：186 1234 9876")
	require.ErrorIs(t, err, ErrBlocked)
}
func TestToolPrivacySensitiveFields(t *testing.T) {
	for _, tc := range []struct{ proto, body string }{
		{"responses", `{"model":"m","input":[{"type":"function_call","call_id":"c","name":"lookup","arguments":"{\"auth\":{\"password\":\"synthetic-private\"}}"}]}`},
		{"messages", `{"model":"m","max_tokens":1,"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"demo","input":{"access_token":"synthetic-private"}}]}]}`},
	} {
		x, err := NewEngine(nil).Prepare(tc.proto, []byte(tc.body), 1, 1)
		require.ErrorIs(t, err, ErrBlocked)
		require.Nil(t, x)
	}
	x, err := NewEngine(nil).Prepare("responses", []byte(`{"model":"m","input":"hello","tools":[{"type":"function","name":"example","parameters":{"type":"object","properties":{"password":{"type":"string"}}}}]}`), 1, 1)
	require.NoError(t, err)
	x.Close()
}
