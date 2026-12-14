package privacy

import (
	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Supplement the library's developer-oriented exceptions for synthetic domains,
// explicit contact fields and Chinese street addresses. No values are cached.
var (
	mailbox     = regexp.MustCompile(`(?i)[a-z0-9_+%-]+(?:\.[a-z0-9_+%-]+)*@[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:invalid|test|example|localhost|example\.(?:com|net|org)|[a-z]{2,24})\b`)
	named       = regexp.MustCompile(`(?:姓名|联系人|收件人|收货人|经办人?|申请人|记录人?|签收人|负责人|作者|承办人)["'“” \t]*[：:|=]["'“” \t]*([\p{Han}]{2,4})(?:$|[\s"'”“。！,，;；|、])`)
	street      = regexp.MustCompile(`(?:[\p{Han}]{2,8}省)?[\p{Han}]{2,8}(?:市|县)[\p{Han}]{1,12}(?:区|县|镇|乡)[\p{Han}]{1,20}(?:街|巷|路|里|村|苑|大厦|小区|大道)[0-9]{1,6}(?:号院|号楼|号|幢|栋|单元|室|组|层)(?:[0-9A-Za-z]{1,5}(?:座|室|门|层|单元|幢|栋)){0,4}`)
	mobile      = regexp.MustCompile(`(?:\+86[ -]?)?1[3-9][0-9][ -]?[0-9]{4}[ -]?[0-9]{4}`)
	phoneBefore = regexp.MustCompile(`(?i)(?:电话|手机|号码|回拨|请拨|拨打|热线|打|短信发到|联络|致电|tel|mobile|phone)["'\s:：=（(|]{0,8}$`)
	phoneAfter  = regexp.MustCompile(`^(?:[\s）)]{0,4})(?:是)?(?:备用)?(?:号码|电话|手机|找我)`)
)

func phoneRanges(s string) [][2]int {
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
			ranges = append(ranges, [2]int{a, b})
		}
	}
	return ranges
}
func (p *scanner) contacts(s string) error {
	if strings.Contains(s, "@") {
		for i, v := range mailbox.FindAllString(s, 2049) {
			if i == 2048 {
				return ErrBlocked
			}
			if strings.Contains(strings.ToLower(v), "@example.") || strings.HasSuffix(strings.ToLower(v), ".invalid") || strings.HasSuffix(strings.ToLower(v), ".test") || strings.Contains(strings.ToLower(v), ".example.") {
				if err := p.remember(v); err != nil {
					return err
				}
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
	for i, m := range named.FindAllStringSubmatch(s, 2049) {
		if i == 2048 {
			return ErrBlocked
		}
		if magpie.IsFullName(m[1]) {
			if err := p.remember(m[1]); err != nil {
				return err
			}
		}
	}
	for i, m := range street.FindAllString(s, 2049) {
		if i == 2048 {
			return ErrBlocked
		}
		v := m
		for _, prefix := range []string{"搬到了", "搬到", "寄到", "送到", "位于", "住在", "在"} {
			if strings.HasPrefix(v, prefix) {
				v = strings.TrimPrefix(v, prefix)
				break
			}
		}
		if err := p.remember(v); err != nil {
			return err
		}
	}
	return nil
}
