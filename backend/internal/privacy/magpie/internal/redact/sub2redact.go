// Sub2Redact uses upstream name cues independently of its optional ML backend.
package redact

import (
	"unicode"
	"unicode/utf8"
)

// FullNameStarts bounds the possible surname offsets for IsFullName on two
// to four Han characters. mayStart includes all single and compound surnames.
func FullNameStarts(s string) (first, last int) {
	first, last = -1, -1
	for i, r := range s {
		if r >= utf8.RuneSelf && mayStart[r] {
			next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
			if unicode.Is(unicode.Han, next) {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
	}
	return
}

func VisitChineseNames(s string, visit func(string) error) error {
	return VisitChineseNameSpans(s, func(start, end int) error { return visit(s[start:end]) })
}

// VisitChineseNameSpans also exposes offsets for contextual validation.
// Identical words at separate positions need not both be names.
func VisitChineseNameSpans(s string, visit func(start, end int) error) error {
	for _, hit := range zhNameSpans(s, nil, false) {
		if err := visit(hit.start, hit.end); err != nil {
			return err
		}
	}
	return nil
}

// IsFullName checks short, explicitly labelled fields using Magpie's surname lists.
func IsFullName(s string) bool {
	r := []rune(s)
	if len(r) < 2 || len(r) > 4 {
		return false
	}
	if len(r) > 2 {
		for _, surname := range zhCompound {
			if surname == string(r[:2]) {
				return true
			}
		}
	}
	return len(r) <= 3 && isSurname[r[0]] && !zhWord(s)
}
