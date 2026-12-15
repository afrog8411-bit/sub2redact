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
	personRole     = `(?:联系人|收件人|收货人|发件人|寄件人|经办人|申请人|记录人|签收人|负责人|作者|承办人|预约人|来访[者人]|访客|登记人|审核人|审批人|提交人|提单人|发起人|接班人|值班人|报销人|来电人|署名)`
	englishName    = `(?i:\b(?:customer|client|visitor|guest|recipient|contact|sender|user|full|real|legal|person|applicant|employee|patient|owner)[ _.-]?name)`
	personPrefix   = `(?:客户|员工|用户|本人|真实|法定|` + personRole + `)`
	personField    = `(?:姓名|名字|(?:^|[^\p{Han}]|[我你他她您]的?|` + personPrefix + `)全名|经办|记录|` + personRole + `|` + englishName + `)`
	formValue      = `(?:(?:输入框|文本框|一栏|栏位|字段|栏)(?:里|内|中)?)?(?:填(?:写)?|写|录入|显示|登记|标注)(?:的[是为]|[为成作着了])`
	fieldSeparator = `["'”’\]】 \t　]*(?:[：:|｜=＝是为「『【（(“]|\s+|` + formValue + `)`
	personCue      = `(?:[我他她]叫|名叫|叫做|[我他她]是|(?:用户|客户|同事|访客|顾客)叫|(?:请|麻烦)(?:让|找|通知|联系|转告)|(?:转交|转发|送|寄|转|交|递|写信|发)给(?:同事|客户|用户)?)`
	nameStart      = `["'“‘「『【（(\[\s　]*([\p{Han}]{2,4}?)`
	nameEnd        = `(?:了?(?:$|[\s\p{P}\p{Zs}|｜])|先生|女士|老师|同学|经理|医生|上班|下班|签收|签字|领取|回电|回话|回复|确认|登记|处理|办理|负责|一起)`
)

var (
	named = regexp.MustCompile(`(?:` + personField + fieldSeparator + `|` + personCue + `)` + nameStart + nameEnd)
	// 由 and 经 alone also introduce reasons and processes. Require a
	// corresponding action on the other side of the name.
	signedName    = regexp.MustCompile(`[由经]` + nameStart + `["'”’」』】）)\]\s　]*(?:签字|签名|签收|审批|审核|复核|经办)`)
	companionName = regexp.MustCompile(`[和与跟]` + nameStart + `["'”’」』】）)\]\s　]*(?:一起|一同|共同出席|共同参加)`)
	nameColumn    = regexp.MustCompile(`^(?:` + personPrefix + `?(?:姓名|全名)|` + personRole + `|` + englishName + `)$`)
	nameCell      = regexp.MustCompile(`^\p{Han}{2,4}$`)
	tableDivider  = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*\|`)
	insertColumns = regexp.MustCompile("(?i)\\binsert\\s+(?:ignore\\s+)?into\\s+[\\w\\p{Han}.`\"\\[\\]]+\\s*\\(([^()]*)\\)\\s*values\\s*")
	insertRow     = regexp.MustCompile(`^\s*\(([^()]*)\)\s*(,?)`)
)

// These delimiters may be consumed at an edge, but never *inside* either
// name expression. Keep the adjacent delimiters and all intervening bytes,
// including unbounded whitespace. Table headers and SQL still use all of s.
func nameWindow(s string) (int, int) {
	if len(s) < 1024 {
		return 0, len(s)
	}
	first, last := magpie.FullNameStarts(s)
	if first < 0 {
		return 0, 0
	}
	const boundaries = ",;!?/{}&%#，；！？。"
	begin := max(0, strings.LastIndexAny(s[:first], boundaries))
	end := len(s)
	if i := strings.IndexAny(s[last:], boundaries); i >= 0 {
		_, size := utf8.DecodeRuneInString(s[last+i:])
		end = last + i + size
	}
	return begin, end
}

func (p *scanner) labeledNames(s string) error {
	begin, end := nameWindow(s)
	if begin == end {
		return nil
	}
	for _, re := range []*regexp.Regexp{named, signedName, companionName} {
		for i, m := range re.FindAllStringSubmatchIndex(s[begin:end], 2049) {
			if i == 2048 {
				return ErrBlocked
			}
			for j := range m {
				m[j] += begin
			}
			// A pipe in a Markdown header separates two labels, even
			// when the second one also starts with a surname.
			if strings.Contains(s[m[0]:m[2]], "|") {
				_, next, ok := strings.Cut(s[m[3]:min(len(s), m[3]+1024)], "\n")
				if ok && tableDivider.MatchString(next) {
					continue
				}
			}
			v := s[m[2]:m[3]]
			if magpie.IsFullName(v) {
				if err := p.rememberKind("PERSON", v); err != nil {
					return err
				}
			}
		}
	}
	if strings.Contains(s, "\n") && strings.ContainsAny(s, ",|\t") {
		if err := p.nameTables(s); err != nil {
			return err
		}
	}
	if strings.Contains(s, "(") {
		for i, m := range insertColumns.FindAllStringSubmatchIndex(s, 2049) {
			if i == 2048 {
				return ErrBlocked
			}
			columns := strings.Split(s[m[2]:m[3]], ",")
			indices := nameColumns(columns)
			rest := s[m[1]:]
			for len(indices) > 0 {
				row := insertRow.FindStringSubmatch(rest)
				if row == nil {
					break
				}
				if err := p.nameCells(splitNameRow(row[1], ","), len(columns), indices); err != nil {
					return err
				}
				if row[2] == "" {
					break
				}
				rest = rest[len(row[0]):]
			}
		}
	}
	return nil
}

// Quoted CSV fields and SQL string literals may contain commas. Keep
// their source spelling, including doubled quotes, for exact restoration.
func splitNameRow(line, sep string) []string {
	if !strings.ContainsAny(line, "'\"") {
		return strings.Split(line, sep)
	}
	var cells []string
	var quote byte
	start := 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				if i+1 < len(line) && line[i+1] == quote {
					i++
				} else {
					quote = 0
				}
			}
		case c == sep[0]:
			cells = append(cells, line[start:i])
			start = i + 1
		case i == start && c == ' ':
			start++
		case i == start && (c == '\'' || c == '"'):
			quote = c
		}
	}
	if quote != 0 {
		return nil
	}
	return append(cells, line[start:])
}

// Only match complete cells under a named column. Differing row widths
// cannot reliably identify the column.
func nameColumns(cells []string) []int {
	var indices []int
	for i, cell := range cells {
		if nameColumn.MatchString(strings.Trim(strings.TrimSpace(cell), "`'\"[]")) {
			indices = append(indices, i)
		}
	}
	return indices
}

func (p *scanner) nameCells(cells []string, width int, indices []int) error {
	if len(cells) != width {
		return nil
	}
	for _, i := range indices {
		v := strings.Trim(strings.TrimSpace(cells[i]), "'\"")
		if nameCell.MatchString(v) && magpie.IsFullName(v) {
			if err := p.rememberKind("PERSON", v); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *scanner) nameTables(s string) error {
	var indices []int
	var width int
	var separator string
	for line := range strings.SplitSeq(s, "\n") {
		pos := strings.IndexAny(line, ",|\t")
		if pos < 0 {
			indices = nil
			continue
		}
		sep := line[pos : pos+1]
		if sep == "|" {
			line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "|"), "|")
		}
		cells := splitNameRow(line, sep)
		if len(indices) > 0 && sep == separator && len(cells) == width {
			if err := p.nameCells(cells, width, indices); err != nil {
				return err
			}
			continue
		}
		indices, width, separator = nameColumns(cells), len(cells), sep
	}
	return nil
}
