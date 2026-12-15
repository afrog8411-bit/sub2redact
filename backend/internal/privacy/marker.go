package privacy

import (
	"context"
	"strings"
)

const maxMarkerBytes = len("{{ADDRESS_abcdefgh}}")

var markerHeads = [...]string{"{{EMAIL_", "{{PHONE_", "{{PERSON_", "{{ADDRESS_", "{{TERM_"}

// Return the size of a complete leading tag and whether the entire input is
// still a valid unfinished prefix. Ordinary template braces must survive.
func parseMarker(s string) (int, bool) {
	if len(s) == 0 || s[0] != '{' {
		return 0, false
	}
	for _, head := range markerHeads {
		if len(s) < len(head) {
			if strings.HasPrefix(head, s) {
				return 0, true
			}
			continue
		}
		if !strings.HasPrefix(s, head) {
			continue
		}
		for i := 0; i < 10; i++ {
			pos := len(head) + i
			if pos >= len(s) {
				return 0, true
			}
			b := s[pos]
			if i >= 8 {
				if b != '}' {
					return 0, false
				}
			} else if !(b >= 'a' && b <= 'z' || b >= '2' && b <= '7') {
				return 0, false
			}
		}
		return len(head) + 10, false
	}
	return 0, false
}
func markerLen(s string) int     { n, _ := parseMarker(s); return n }
func markerPrefix(s string) bool { _, prefix := parseMarker(s); return prefix }
func containsMarker(s string) bool {
	if strings.Contains(s, "[[SR:") {
		return true
	}
	for {
		i := strings.Index(s, markerStart)
		if i < 0 {
			return false
		}
		if markerLen(s[i:]) != 0 {
			return true
		}
		s = s[i+1:]
	}
}

type modelKindsKey struct{}

func modelKind(ctx context.Context, value string) string {
	if ctx != nil {
		kinds, _ := ctx.Value(modelKindsKey{}).(map[string]string)
		if k := kinds[value]; k != "" {
			return k
		}
	}
	return "TERM"
}
