package privacy

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

// Only discard a prediction inside a positively identified non-value. The
// rule scanner runs independently. In particular, neither a low score nor a
// short span is grounds to discard a secret, and card spans never qualify.
func irrelevantModelSpan(text string, s magpie.Span) bool {
	if s.Start < 0 || s.Start >= s.End || s.End > len(text) {
		return false
	}
	v := text[s.Start:s.End]
	switch s.Label {
	case "common_secret":
		return modelCodePlaceholder(text, s.Start, s.End)
	case "private_person":
		// Magpie treats weekday words as common nouns. Require a
		// scheduling context too, since a weekday can be a real name.
		return modelDelimiter(v) || nonPersonalPhrase(text, s.Start, s.End) || modelWeekday.MatchString(v) && !magpie.IsFullName(v) &&
			modelScheduleBefore.MatchString(text[:s.Start]) && modelScheduleAfter.MatchString(text[s.End:])
	case "phone":
		return modelDelimiter(v) || modelEpochField(text, s.Start, s.End)
	case "account":
		return modelEpochField(text, s.Start, s.End) || modelDDLTable(text, s.Start, s.End)
	}
	return false
}

// Only exclude a lowercase application table identifier in an unambiguous
// schema declaration. DML, quoted identifiers, default values, comments and
// any runtime data remain subject to the full account policy.
var ddlTable = regexp.MustCompile(`^[ \t]*(?i:ALTER\s+TABLE)\s+([a-z][a-z_]{0,48}_(?:logs|events|stats|jobs))\s+(?i:ADD\s+COLUMN\s+[a-z_]{1,48}\s+(?:TEXT|INT|BOOLEAN|TIMESTAMP)(?:\s+DEFAULT\s+NULL)?)\s*;?[ \t]*$`)

func modelDDLTable(text string, start, end int) bool {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	line, _, _ := strings.Cut(text[lineStart:], "\n")
	m := ddlTable.FindStringSubmatchIndex(line)
	return m != nil && start-lineStart >= m[2] && end-lineStart <= m[3]
}

func modelDelimiter(v string) bool {
	return strings.IndexFunc(v, func(r rune) bool { return !unicode.IsPunct(r) && !unicode.IsSpace(r) }) < 0
}

const modelTimeName = `(?:timestamp|unix_?time|epoch|(?:started|ended|finished|created|updated|expires)_?at)(?:_?ms)?`

var (
	modelWeekday        = regexp.MustCompile(`^周[一二三四五六日天末]$`)
	modelScheduleBefore = regexp.MustCompile(`(?:[上下每本这]个?|(?:^|[\s\p{P}])请|改到|定在|安排在|等到)$`)
	modelScheduleAfter  = regexp.MustCompile(`^(?:早上|上午|中午|下午|晚上|联系|回电|致电|见面|开会|处理|取件|送达|上班|下班)`)
	modelTimeField      = regexp.MustCompile(`(?i)(?:^|[\s,;{])(?:` + modelTimeName + `|"` + modelTimeName + `")[ \t]*[:=][ \t]*$`)
)

// Guard sometimes labels just a few digits. Check Magpie's Unix time
// shape on the entire numeric field, never on the predicted fragment.
func modelEpochField(text string, start, end int) bool {
	for start > 0 && end-start <= 13 && text[start-1] >= '0' && text[start-1] <= '9' {
		start--
	}
	for end < len(text) && end-start <= 13 && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	v := text[start:end]
	if (len(v) != 10 && len(v) != 13) || v[0] != '1' || strings.Trim(v, "0123456789") != "" {
		return false
	}
	if end < len(text) && !strings.ContainsRune(" \t\r\n,;}", rune(text[end])) {
		return false
	}
	if tail := strings.TrimLeft(text[end:], " \t"); tail != "" && tail[0] >= '0' && tail[0] <= '9' {
		return false // possibly part of a longer, grouped account number
	}
	return modelTimeField.MatchString(text[:start])
}

const (
	modelEnvName = `[A-Z]{1,16}(?:_[A-Z]{1,16})*`
	modelEnvArg  = `(?:'` + modelEnvName + `'|"` + modelEnvName + `")`
	modelEnvCall = `(?:os\.getenv|os\.Getenv|System\.getenv|getenv)\([ \t]*` + modelEnvArg + `[ \t]*\)`
	modelEnvRead = `os\.environ\[` + modelEnvArg + `\]|process\.env\.` + modelEnvName
)

var (
	modelEnvIdentifier = regexp.MustCompile(`\b` + modelEnvName + `\b`)

	// An assignment must occupy the entire line. Its only optional comment
	// is a labelled, short work item reference. Free text, defaults, quoted
	// values and additional expressions may contain real credentials.
	modelAssignment = regexp.MustCompile(`^[ \t]*(?:(?:let|var|const|val|final)[ \t]+)?[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*[ \t]*:?=[ \t]*` +
		`(None|null|nil|undefined|` + modelEnvCall + `|` + modelEnvRead + `)` +
		`[ \t]*;?(?:[ \t]+(?://|#)[ \t]*((?i:issue|bug|ticket|task|story|test|case|build|pr)[ \t]+#?[0-9]{1,6}))?[ \t]*\r?$`)
)

func modelCodePlaceholder(text string, start, end int) bool {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	line, _, _ := strings.Cut(text[lineStart:], "\n")
	m := modelAssignment.FindStringSubmatchIndex(line)
	if m == nil {
		return false
	}
	rhs := line[m[2]:m[3]]
	switch rhs {
	case "None", "null", "nil", "undefined":
		// A bare password=None could also be form data or an env literal.
		if !strings.ContainsAny(strings.TrimSpace(line), " \t:;") {
			return false
		}
	default:
		if !magpie.SecretName(modelEnvIdentifier.FindString(rhs)) {
			return false
		}
	}
	start, end = start-lineStart, end-lineStart
	return start >= m[2] && end <= m[3] || start >= m[4] && end <= m[5]
}
