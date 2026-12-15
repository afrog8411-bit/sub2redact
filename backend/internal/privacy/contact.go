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
	mailbox     = regexp.MustCompile(`(?i)[a-z0-9_+%-]+(?:\.[a-z0-9_+%-]+)*@[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:invalid|test|example|localhost|example\.(?:com|net|org)|[a-z]{2,24})\b`)
	mobile      = regexp.MustCompile(`(?:\+86[ -]?)?1[3-9][0-9][ -]?[0-9]{4}[ -]?[0-9]{4}`)
	phoneBefore = regexp.MustCompile(`(?i)(?:电话|手机(?:号(?:码)?)?|号码|回拨|请拨|拨打|热线|打|短信发到|联络|联系|致电|回电|拨|\b(?:tel|mobile|phone|callback|call(?: me)?(?: at)?))(?:是|为)?["'\s\]:：=（(|]{0,8}$`)
	phoneAfter  = regexp.MustCompile(`^(?:[\s）)]{0,4})(?:是)?(?:备用)?(?:号码|电话|手机|找我)`)
)

func phoneRanges(raw string) [][2]int {
	s := foldHeaderWidth(raw)
	indices := rawOffsets{raw: raw, identity: len(s) == len(raw)}
	// All accepted numbers contain a 1 followed by a digit from 3 to 9.
	// Skip the regex engine for common long source files with no such pair.
	if len(s) < 11 || !strings.Contains(s, "1") {
		return nil
	}
	var ranges [][2]int
	for _, m := range mobile.FindAllStringIndex(s, -1) {
		a, b := m[0], m[1]
		if a > 0 && s[a-1] >= '0' && s[a-1] <= '9' || b < len(s) && s[b] >= '0' && s[b] <= '9' {
			continue
		}
		if phoneBefore.MatchString(s[max(0, a-56):a]) || phoneAfter.MatchString(s[b:min(len(s), b+48)]) {
			ranges = append(ranges, [2]int{indices.next(a), indices.next(b)})
		}
	}
	return ranges
}
func (p *scanner) contacts(s string) error {
	if strings.ContainsAny(s, "@＠") {
		norm := foldHeaderWidth(s)
		indices := rawOffsets{raw: s, identity: len(norm) == len(s)}
		for i, m := range mailbox.FindAllStringIndex(norm, 2049) {
			if i == 2048 {
				return ErrBlocked
			}
			a, b := indices.next(m[0]), indices.next(m[1])
			if err := p.remember(s[a:b]); err != nil {
				return err
			}
		}
	}
	if len(s) == 0 {
		return nil
	}
	for _, m := range phoneRanges(s) {
		if err := p.remember(s[m[0]:m[1]]); err != nil {
			return err
		}
	}
	if len(s) == utf8.RuneCountInString(s) {
		return nil
	}
	if err := magpie.VisitChineseNames(s, p.remember); err != nil {
		return err
	}
	return p.labeledNamesAndAddresses(s)
}
