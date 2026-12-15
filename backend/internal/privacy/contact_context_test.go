package privacy

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/stretchr/testify/require"
)

func TestContactContextScope(t *testing.T) {
	for _, c := range []struct {
		input, v string
		omit     bool
	}{
		{"请给字段加长度限制", "段加长", true},
		{"同事段加长先生", "段加长", false},
		{"添加用户时输入 dev@example.org", "时输入", true},
		{"同事时输入先生", "时输入", false},
		{"客户全名是姜云泽。", "全名", true},
		{"客户全名先生的回信", "全名", false},
		{"小程序打开了", "小程序", false},
		{"这个小程序登录报错", "小程序", true},
		{"页面空白，小程序登录报错", "小", true},
		{"页面空白，小程登录报错", "小", false},
		{"同事小程序开发了一个工具", "小程序", false},
	} {
		i := strings.Index(c.input, c.v)
		require.Equal(t, c.omit, nonPersonalPhrase(c.input, i, i+len(c.v)))
	}
}

func TestModelDDLAccountIdentifier(t *testing.T) {
	for _, c := range []struct {
		sql, field string
		omit       bool
	}{
		{"ALTER TABLE task_logs ADD COLUMN created_at TIMESTAMP DEFAULT NULL", "task_logs", true},
		{"alter table queue_events add column status text;", "queue", true},
		{"UPDATE queue_events SET status = 'complete'", "queue", false},
		{"ALTER TABLE queue_events ADD COLUMN status TEXT DEFAULT 'new'", "queue", false},
		{"ALTER TABLE queue_events ADD COLUMN status TEXT; -- additional", "queue", false},
		{"ALTER TABLE contact_123_logs ADD COLUMN status TEXT", "contact", false},
		{"ALTER TABLE 'contact_logs' ADD COLUMN status TEXT", "contact", false},
		{"ALTER TABLE queue_events ADD COLUMN status TEXT", "status", false},
		{"ALTER TABLE queue_events ADD COLUMN status TEXT", "events ADD", false},
	} {
		i := strings.Index(c.sql, c.field)
		for _, label := range []string{"account", "payment_card", "common_secret"} {
			require.Equal(t, c.omit && label == "account", irrelevantModelSpan(c.sql, magpie.Span{Start: i, End: i + len(c.field), Label: label}))
		}
	}
}

func TestSupplementalPhoneContexts(t *testing.T) {
	for _, c := range []struct{ left, value, right string }{
		{"公司座机：", "021-55501234", "，工作日。"},
		{"座机：", "（010）55501234", " 分机未填"},
		{"private.contact_phone='", "181 0000 0000", "'"},
		{"\n| 手机号 | 部门 |\n| --- | --- |\n| ", "187-0000-0000", " | 工程 |"},
		{"请按这个联系方式回电，电话输入框填的是“", "１３９－００００－００００", "”"},
	} {
		s := c.left + c.value + c.right
		require.Equal(t, [][2]int{{len(c.left), len(c.left) + len(c.value)}}, phoneRanges(s))
	}
	for _, s := range []string{
		"订单号=010-55501234", "order_id=138-0000-0000", "手机号码输入框：12345678901234567",
		"phone_number = null\ncount=138-0000-0000", "客服电话为空。编号=010-55501234",
		"timestamp=1700000000000", "电话簿\nID,状态\n010-55501234,open",
	} {
		require.Empty(t, phoneRanges(s))
	}
}
