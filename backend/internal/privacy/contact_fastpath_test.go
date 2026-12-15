package privacy

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/stretchr/testify/require"
)

func TestLongContactScanParity(t *testing.T) {
	// Compare the optimized window scan to the unsliced expressions on
	// a fixed corpus including adjacent, malformed and folded domains.
	r := rand.New(rand.NewPCG(872, 314159))
	pieces := []string{
		"\n", ",", ";", "/", "( ", ")", "\t", "#", "@", "_", "+", "%", ".", "🌏", " ",
		"alpha+dev@staging.example.com", "x.K@ab.ſſ", "mail@site.dev_tail", "@ref@host.invalid",
		"联系：甲乙", "全角　", "０１０－５５５０００００", "a@x.org/one", "a.b.c@a.b.c.us",
		"12034", "12", "8", "０", "Ｈｉ＠Example．ｏｒｇ", "\u2010", "\u00a0", "\u202f",
	}
	digits := regexp.MustCompile(`[0-9]{4}`)
	for range 32 {
		var b strings.Builder
		for range 500 {
			part := pieces[r.IntN(len(pieces))]
			require.Equal(t, strings.Map(foldASCII, part), foldHeaderWidth(part))
			b.WriteString(part)
		}
		s := foldHeaderWidth(b.String())
		start, end := phoneWindow(s)
		require.Equal(t, digits.MatchString(s), start < end)
		require.Equal(t, phoneNumber.FindAllString(s, -1), phoneNumber.FindAllString(s[start:end], -1))
		for _, limit := range []int{1, 7, 2049} {
			require.Equal(t, mailbox.FindAllStringIndex(s, limit), mailboxRanges(s, limit))
		}
	}
}

func TestNameWindowKeepsFieldsAndContext(t *testing.T) {
	for _, boundary := range []string{"。", "；", ",", "?", "{}", ": // ", "\n", "！", "=", "  "} {
		for _, field := range []string{
			"姓名：" + strings.Repeat(" ", 1400) + "陈知远。", "我的全名为「欧阳小溪」。",
			"由上官明哲签字", "const legalName = '顾清和';", "联系人：赵青，发给宋知明。",
			"申请人＝【司马青】", "他是韩知远，审批人是庄明之。", "全名：林小春。",
		} {
			s := strings.Repeat("void example(){ return 1; } ", 70) + boundary + field + boundary + strings.Repeat("int x=1;", 200)
			begin, end := nameWindow(s)
			require.Less(t, begin, end)
			for _, expr := range []*regexp.Regexp{named, signedName, companionName} {
				var uncut, window []string
				for _, m := range expr.FindAllStringSubmatch(s, -1) {
					if magpie.IsFullName(m[1]) {
						uncut = append(uncut, m[1])
					}
				}
				for _, m := range expr.FindAllStringSubmatch(s[begin:end], -1) {
					if magpie.IsFullName(m[1]) {
						window = append(window, m[1])
					}
				}
				require.Equal(t, uncut, window)
			}
		}
	}
}

func TestLongContactNoTailSkip(t *testing.T) {
	engine := NewEngine(nil)
	for _, name := range []string{"周冬雪", "上官知明", "赵欣", "司马安", "欧阳宁", "陶青"} {
		require.True(t, magpie.IsFullName(name))
		first, last := magpie.FullNameStarts("代码 " + name)
		require.Equal(t, len("代码 "), first)
		require.GreaterOrEqual(t, last, first)
		end := " 联系人：" + name + "，座机: 021-55501234，邮箱: ｐｒｏｂｅ＠Ｅｘａｍｐｌｅ．ｏｒｇ"
		content := strings.Repeat("func step() { count++ } ", 5500) + end
		x, err := engine.Prepare("responses", []byte(`{"model":"demo","input":"`+content+`"}`), 1, 2)
		require.NoError(t, err)
		for _, part := range []string{name, "55501234", "ｐｒｏｂｅ"} {
			require.NotContains(t, string(x.Body), part)
		}
		require.Contains(t, x.Restore(string(x.Body)), end)
		x.Close()
	}
}
