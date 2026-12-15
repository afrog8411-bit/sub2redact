package privacy

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

// Require a person field or an action directed at a person. Keep punctuation,
// quotes, array subscripts and the next verb outside the captured name.
const (
	personField    = `(?:姓名|名字|联系人|收件人|收货人|发件人|寄件人|经办人?|申请人|记录人?|签收人|负责人|作者|承办人|预约人|来访[者人]|访客|登记人|审核人|提交人|(?i:\b(?:customer|client|visitor|guest|recipient|contact|sender|user|full|real|person|applicant|employee|patient|owner)[ _.-]?name))`
	fieldSeparator = `["'”’\]】 \t　]*(?:[：:|｜=＝是为「『【（(“]|\s+)`
	personCue      = `(?:[我他她]叫|名叫|叫做|[我他她]是|(?:请|麻烦)(?:让|找|通知|联系|转告)|(?:转交|转发|送|寄|转|交|递|写信|发)给)`
	nameEnd        = `(?:$|[\s\p{P}\p{Zs}|｜]|先生|女士|老师|同学|经理|医生|上班|下班|签收|签字|领取|回电|回话|回复|确认|登记|处理|办理|负责|一起)`
)

var (
	named = regexp.MustCompile(`(?:` + personField + fieldSeparator + `|` + personCue + `)["'“‘「『【（(\[\s　]*([\p{Han}]{2,4}?)` + nameEnd)
	// Match the original characters, including full-width digits and building
	// letters, so the request-local replacement always restores the exact text.
	street     = regexp.MustCompile(`(?:\p{Han}{2,8}(?:省|自治区))?\p{Han}{2,8}(?:市|县|自治州|地区|盟)\p{Han}{1,12}(?:区|县|镇|乡|旗)\p{Han}{1,20}(?:街|巷|路|里|村|苑|大厦|小区|大道)[0-9０-９]{1,6}(?:号院|号楼|号|幢|栋|单元|室|组|层)(?:[0-9０-９A-Za-zＡ-Ｚａ-ｚ]{1,6}(?:号楼|座|室|门|层|单元|幢|栋)){0,4}`)
	streetLead = regexp.MustCompile(`^.*(?:住址|地址|地点|目的地|坐落于|位于|前往|[寄送搬发][往至]|到|在)(?:是|为|了)?`)
	division   = regexp.MustCompile(`省|自治区|市|县|自治州|地区|盟`)
	addressUse = regexp.MustCompile(`(?i)^[\t 　]*[(（][\t 　]*(?:(?:home|office|work|business|residential|billing|shipping|delivery|mailing|primary|secondary)(?: address)?|(?:家庭|住宅|办公|单位|公司|收货|邮寄|备用)(?:地址)?)[\t 　]*[)）]$`)
)

// A run of Han characters before the first administrative division can
// contain the preceding clause. Only cut at a cue before that division,
// leaving at least the two characters required for the place name.
func streetValue(value string) string {
	if loc := division.FindStringIndex(value); loc != nil {
		region := value[:loc[0]]
		if lead := streetLead.FindStringIndex(region); lead != nil && utf8.RuneCountInString(region[lead[1]:]) >= 2 {
			return value[lead[1]:]
		}
	}
	return value
}

func (p *scanner) labeledNamesAndAddresses(s string) error {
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
		if err := p.remember(streetValue(m)); err != nil {
			return err
		}
	}
	return nil
}

// Only trim known usage labels after a complete address. Parenthesized
// building, floor and access details may themselves be sensitive.
func trimModelAddress(text string, start, end int) string {
	value := text[start:end]
	if strings.HasSuffix(value, "附近") {
		value = strings.TrimSuffix(value, "附近")
	} else if strings.HasPrefix(text[end:], "近") {
		value = strings.TrimSuffix(value, "附")
	}
	if m := street.FindStringIndex(value); m != nil {
		// The model can stop just before the closing parenthesis.
		tail := value[m[1]:]
		if r, n := utf8.DecodeRuneInString(text[end:]); r == ')' || r == '）' {
			tail = text[start+m[1] : end+n]
		}
		if addressUse.MatchString(tail) {
			value = value[:m[1]]
		}
		if m[0] == 0 {
			value = streetValue(value)
		}
	}
	return value
}
