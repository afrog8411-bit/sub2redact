// Sub2Redact uses upstream name cues independently of its optional ML backend.
package redact

func VisitChineseNames(s string, visit func(string) error) error {
	for _, hit := range zhNameSpans(s, nil, false) {
		if err := visit(s[hit.start:hit.end]); err != nil {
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
