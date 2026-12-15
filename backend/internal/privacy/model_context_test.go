package privacy

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

func TestIrrelevantModelSpan(t *testing.T) {
	for _, tc := range []struct {
		name, label, text, span string
		ignore                  bool
	}{
		{"code nil", "common_secret", "var userKey = nil;", "nil", true},
		{"null fragment", "common_secret", "opts.password = None", "ne", true},
		{"comment fragment", "common_secret", "let callback = null; // ticket #82713", "713", true},
		{"label and number", "common_secret", "p.password = None  # case 7831\r\nnext()", "case 7831", true},
		{"getter", "common_secret", "key = os.getenv('SERVICE_API_KEY')", "SERVICE_API_KEY", true},
		{"environment", "common_secret", "client.token = os.environ[\"AUTH_TOKEN\"]", "AUTH_TOKEN", true},
		{"member", "common_secret", "let pass = process.env.DB_PASSWORD;", "process.env.DB_PASSWORD", true},
		{"unix seconds", "phone", "INFO created_at: 1714518192", "1714518192", true},
		{"epoch fragment", "account", "WARN updatedAt=1750140539884 status=ok", "40539", true},
		{"json timestamp", "account", "{\"timestamp\": 1744211936123}", "1744211936", true},
		{"leading paren", "phone", "回拨（135-8888-1234）", "（", true},
		{"delimiter", "private_person", "名字【】", "【】", true},
		{"weekday", "private_person", "下周四下午开会", "周四", true},
		{"request", "private_person", "请周五回电", "周五", true},
		{"schedule after punctuation", "private_person", "登记成功，请周二联系。", "周二", true},

		{"literal string", "common_secret", "password = \"None\"", "None", false},
		{"ambiguous form value", "common_secret", "password=None", "None", false},
		{"partial password", "common_secret", "password = None42!", "None", false},
		{"credential in comment", "common_secret", "key = None # pin 7318", "7318", false},
		{"unlabelled code", "common_secret", "key = None # 543210", "543210", false},
		{"extra comment", "common_secret", "key = None # issue 31 password=6543", "6543", false},
		{"crosses expression", "common_secret", "token = None # task 4319", "None # task", false},
		{"numeric password", "common_secret", "password=73184", "184", false},
		{"getter default", "common_secret", "password = os.getenv('DB_PASSWORD', 'toy!73184')", "73184", false},
		{"concatenated", "common_secret", "token = os.getenv('AUTH_TOKEN') + 'toy!1234'", "AUTH_TOKEN", false},
		{"token in getter", "common_secret", "token = os.getenv('sk-TEST-ABC123456789')", "ABC123", false},
		{"non-credential argument", "common_secret", "key = os.getenv('REMINDERS')", "REMINDERS", false},
		{"env string", "common_secret", "password = 'process.env.DB_PASSWORD'", "DB_PASSWORD", false},
		{"another line", "common_secret", "let key = null; // ticket 487\npassword = '487'", "'487'", false},
		{"nonvalue left side", "common_secret", "SECRET_A = None", "SECRET_A", false},
		{"card in time field", "payment_card", "created_at=1712047359123", "1712047359123", false},
		{"full card", "account", "timestamp=4111111111111111", "4111111111", false},
		{"timestamp-like account", "account", "account=1712047359123", "1712047359123", false},
		{"substring field", "account", "card_timestamp=1712047359123", "1712047359123", false},
		{"numeric password with date shape", "common_secret", "timestamp=1712047359123", "1712047359123", false},
		{"longer number", "account", "timestamp=17120473591231234", "1712047359123", false},
		{"grouped number", "account", "timestamp=1712047359123 1234", "1712047359123", false},
		{"non-numeric tail", "account", "timestamp=1712047359Z", "1712047359", false},
		{"mobile", "phone", "timestamp=13588881234", "13588881234", false},
		{"parenthesized phone", "phone", "联系（135-8888-1234）", "（135-8888-1234）", false},
		{"symbol secret", "common_secret", "password=(!?#)", "(!?#)", false},
		{"weekday as name", "private_person", "我叫周一，下午见。", "周一", false},
		{"weekday with title", "private_person", "请周五老师联系我", "周五", false},
		{"invitation", "private_person", "邀请周日联系主办方", "周日", false},
		{"surname", "private_person", "请周川回电", "周川", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := strings.Index(tc.text, tc.span)
			if start < 0 {
				t.Fatal("bad annotation")
			}
			s := magpie.Span{Label: tc.label, Start: start, End: start + len(tc.span)}
			if got := irrelevantModelSpan(tc.text, s); got != tc.ignore {
				t.Fatalf("ignore = %t, want %t", got, tc.ignore)
			}
		})
	}
}

func TestModelContextGuardKeepsIndependentBlocks(t *testing.T) {
	const prefix = "key = os.getenv('ACCESS_TOKEN')\n"
	for _, tc := range []struct{ label, value string }{
		{"common_secret", "sample!Qz46"},
		{"account", "1712047359123"},
		{"payment_card", "4111111111111111"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			detect := guardDetector(func(input string) []magpie.Span {
				start := strings.Index(input, "ACCESS_TOKEN")
				spans := []magpie.Span{{Label: "common_secret", Start: start, End: start + len("ACCESS_TOKEN")}}
				if len(input) > len(prefix) {
					spans = append(spans, magpie.Span{Label: tc.label, Start: len(prefix), End: len(input)})
				}
				return spans
			})
			if values, err := detect(prefix); err != nil || len(values) != 0 {
				t.Error("environment lookup was blocked or redacted")
			}
			if values, err := detect(prefix + tc.value); err != ErrBlocked || values != nil {
				t.Error("independent model prediction did not block")
			}
		})
	}
}

func TestModelSpanInvalidOffsets(t *testing.T) {
	for _, s := range []magpie.Span{
		{Label: "common_secret", Start: -1, End: 1},
		{Label: "phone", Start: 1, End: 1},
		{Label: "private_person", Start: 3, End: 2},
		{Label: "account", Start: 1, End: 16},
	} {
		if irrelevantModelSpan("token = None", s) {
			t.Error("invalid span was ignored")
		}
	}
}
