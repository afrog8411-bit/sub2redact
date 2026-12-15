package privacy

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Keep the original bytes, including full-width numbers and building letters.
// A numbered street or village can be followed by a named residential block.
// Without a recognizable street or estate suffix, require both a numbered
// building and a second unit to distinguish a dwelling from a building count.
const (
	addressRegion = `(?:\p{Han}{2,8}(?:省|自治区))?\p{Han}{2,8}(?:市|县|自治州|地区|盟)(?:\p{Han}{1,12}(?:区|县|镇|乡|旗))?`
	addressCode   = `[0-9０-９A-Za-zＡ-Ｚａ-ｚ]{1,6}`
	addressUnit   = addressCode + `(?:号院|号楼|号|座|室|门|层|单元|幢|栋)`
	estateSuffix  = `(?:苑|大厦|小区|公寓|花园|家园|公馆|山庄|新村)`
	siteSuffix    = `(?:街道|街|巷|路|里|弄|胡同|村|大道|` + estateSuffix + `)`
	numberedSite  = `\p{Han}{1,20}` + siteSuffix + `(?:[0-9０-９]{1,6}(?:号院|号楼|号|弄|幢|栋|单元|室|组|层)|[A-Za-zＡ-Ｚａ-ｚ]{1,3}(?:座|栋|幢))`
	building      = addressCode + `(?:号楼|幢|栋|座)`
	residence     = `\p{Han}{1,20}(?:` + estateSuffix + building + `|` + building + addressUnit + `)`
)

var (
	street     = regexp.MustCompile(addressRegion + `(?:` + numberedSite + `(?:` + residence + `)?|` + residence + `)(?:` + addressUnit + `){0,4}`)
	streetLead = regexp.MustCompile(`^.*(?:住址|地址|地点|目的地|坐落于|位于|前往|[寄送搬发][往至]|到|在|(?:写|填|填入|改|换|设|录入|登记|变更|更新)(?:成|的))(?:是|为|了)?`)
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

func (p *scanner) labeledAddresses(s string) error {
	if !strings.ContainsAny(s, "市县州盟区") {
		return nil
	}
	for i, m := range street.FindAllString(s, 2049) {
		if i == 2048 {
			return ErrBlocked
		}
		if err := p.rememberKind("ADDRESS", streetValue(m)); err != nil {
			return err
		}
	}
	return nil
}

var (
	addressOrdinal     = regexp.MustCompile(`^[0-9]{1,6},?$`)
	addressTableHeader = regexp.MustCompile(`(?i)(?:^|\n)(?:序号|行号|index|row[ _-]?no|no\.?),[^,\n]*(?:住址|地址|address)[^,\n]*(?:,[^\n]*)?\r?\n$`)
	addressRowUpdate   = regexp.MustCompile(`(?i)^[ \t]*UPDATE[ \t]+\w+[ \t]+SET[ \t]+\w+[ \t]*=[ \t]*'([^'\r\n]+)'[ \t]+WHERE[ \t]+id[ \t]*=[ \t]*([0-9]{1,6})[ \t]*;?[ \t]*\r?$`)
)

// The model sometimes includes a nearby row number as a separate address.
// Require an explicit index field and a complete address in a different
// field on the same line. A standalone number might be part of a door code.
func addressRowIndex(text string, start, end int) bool {
	if !addressOrdinal.MatchString(text[start:end]) {
		return false
	}
	offset := strings.LastIndexByte(text[:start], '\n') + 1
	line, _, _ := strings.Cut(text[offset:], "\n")
	var location string
	if start == offset && addressTableHeader.MatchString(text[:start]) {
		number, rest, ok := strings.Cut(line, ",")
		if !ok || number != strings.TrimSuffix(text[start:end], ",") {
			return false
		}
		location, _, _ = strings.Cut(rest, ",")
		location = strings.Trim(location, " \t\r\"")
	} else if m := addressRowUpdate.FindStringSubmatchIndex(line); m != nil && start == offset+m[4] && end == offset+m[5] {
		location = line[m[2]:m[3]]
	}
	return location != "" && street.FindString(location) == location
}

// Only trim known usage labels after a complete address. Parenthesized
// building, floor and access details may themselves be sensitive.
func trimModelAddress(text string, start, end int) string {
	if addressRowIndex(text, start, end) {
		return ""
	}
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
