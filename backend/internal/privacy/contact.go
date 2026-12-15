package privacy

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

// Supplement the library's developer-oriented exceptions for synthetic domains,
// explicit contact fields and Chinese street addresses. No values are cached.
var (
	mailbox = regexp.MustCompile(`(?i)[a-z0-9_+%-]+(?:\.[a-z0-9_+%-]+)*@[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:invalid|test|example|localhost|example\.(?:com|net|org)|[a-z]{2,24})\b`)
	// Landlines overlap many business identifiers. Require phone context
	// even when the number is separated into plausible groups.
	phoneNumber = regexp.MustCompile(`(?:\+86[ -]?)?(?:1[3-9][0-9][ -]?[0-9]{4}[ -]?[0-9]{4}|(?:0[1-9][0-9]{1,2}|\(0[1-9][0-9]{1,2}\))[ -]?[0-9]{7,8})`)
	phoneBefore = regexp.MustCompile(`(?i)(?:电话(?:号码)?|手机(?:号(?:码)?)?|号码|座机|回拨|请拨|拨打|热线|打|短信发到|联络|联系方式|联系|致电|回电|拨|\bcall(?: me)?(?: at)?|(?:\b|_)(?:(?:contact|user|customer|office|home|work|emergency|personal)[_. -]?)?(?:tel(?:ephone)?|mobile|phone|callback|caller|landline|fax|cell)(?:[_. -]?(?:number|num|no))?)(?:输入框|字段|一栏)?(?:打印成|显示为|写成|写的|填写|输入|填入|填的|填|留的)?(?:是|为|了)?["'“‘「『【\s\]:＝=:(|]{0,8}$`)
	phoneColumn = regexp.MustCompile(`(?i)(?:^|\n)[ \t|]*(?:(?:联系|收件人|客户)?电话(?:号码)?|手机(?:号(?:码)?)?|座机|phone|mobile|tel)[ \t]*[,|][^\n]{1,48}\r?\n(?:[ \t|:-]{3,48}\r?\n)?[ \t|]*$`)
	phoneAfter  = regexp.MustCompile(`^(?:[\s)]{0,4})(?:是)?(?:备用)?(?:号码|电话|手机|找我|联系我)`)
)

// Every accepted phone has four contiguous digits and is shorter than 24
// bytes after width folding. Keep enough context to include the whole number.
func phoneWindow(s string) (int, int) {
	run, first, last := 0, -1, -1
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			run = 0
			continue
		}
		run++
		if run >= 4 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0, 0
	}
	return max(0, first-24), min(len(s), last+24)
}

func phoneRanges(raw string) [][2]int {
	s := foldHeaderWidth(raw)
	indices := rawOffsets{raw: raw, identity: len(s) == len(raw)}
	if len(s) < 10 || !strings.ContainsAny(s, "01") {
		return nil
	}
	from, to := phoneWindow(s)
	if from == to {
		return nil
	}
	var ranges [][2]int
	for _, m := range phoneNumber.FindAllStringIndex(s[from:to], -1) {
		a, b := from+m[0], from+m[1]
		if a > 0 && s[a-1] >= '0' && s[a-1] <= '9' || b < len(s) && s[b] >= '0' && s[b] <= '9' {
			continue
		}
		before := s[max(0, a-160):a]
		if phoneBefore.MatchString(before[max(0, len(before)-72):]) || phoneAfter.MatchString(s[b:min(len(s), b+48)]) ||
			strings.IndexByte(before, '\n') >= 0 && phoneColumn.MatchString(before) {
			ranges = append(ranges, [2]int{indices.next(a), indices.next(b)})
		}
	}
	return ranges
}

// Limit regex work to runs that contain an at-sign. The boundaries exclude
// only ASCII punctuation that can never occur in mailbox. A non-ASCII byte
// stays in the window, including any case-fold equivalents accepted by Go.
func mailboxByte(b byte) bool {
	return b >= 128 || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
		b == '@' || b == '.' || b == '_' || b == '+' || b == '%' || b == '-'
}

func mailboxRanges(s string, limit int) (out [][]int) {
	if len(s) < 1024 {
		return mailbox.FindAllStringIndex(s, limit)
	}
	for next := 0; next < len(s) && len(out) < limit; {
		i := strings.IndexByte(s[next:], '@')
		if i < 0 {
			break
		}
		start, end := next+i, next+i+1
		for start > next && mailboxByte(s[start-1]) {
			start--
		}
		for end < len(s) && mailboxByte(s[end]) {
			end++
		}
		for _, m := range mailbox.FindAllStringIndex(s[start:end], limit-len(out)) {
			m[0] += start
			m[1] += start
			out = append(out, m)
		}
		next = end + 1
	}
	return
}

func (p *scanner) contacts(s string) error {
	if strings.IndexByte(s, '@') >= 0 || strings.Contains(s, "＠") {
		norm := foldHeaderWidth(s)
		indices := rawOffsets{raw: s, identity: len(norm) == len(s)}
		for i, m := range mailboxRanges(norm, 2049) {
			if i == 2048 {
				return ErrBlocked
			}
			a, b := indices.next(m[0]), indices.next(m[1])
			if err := p.rememberKind("EMAIL", s[a:b]); err != nil {
				return err
			}
		}
	}
	if len(s) == 0 {
		return nil
	}
	for _, m := range phoneRanges(s) {
		if err := p.rememberKind("PHONE", s[m[0]:m[1]]); err != nil {
			return err
		}
	}
	if len(s) == utf8.RuneCountInString(s) {
		return nil
	}
	if err := magpie.VisitChineseNameSpans(s, func(start, end int) error {
		if nonPersonalPhrase(s, start, end) {
			return nil
		}
		return p.rememberKind("PERSON", s[start:end])
	}); err != nil {
		return err
	}
	if err := p.labeledNames(s); err != nil {
		return err
	}
	return p.labeledAddresses(s)
}
