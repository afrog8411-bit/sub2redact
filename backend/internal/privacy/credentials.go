package privacy

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

// Width folding is only a detection view. Always take the actual marker
// value from the original UTF-8 text, including the original punctuation.
func foldASCII(r rune) rune {
	switch {
	case r >= 0xff01 && r <= 0xff5e:
		return r - 0xfee0
	case r == 0x3000 || r == 0xa0 || r == 0x202f:
		return ' '
	case r == 0x2010 || r == 0x2011:
		return '-'
	}
	return r
}

func foldHeaderWidth(s string) string {
	// UTF-8 leading bytes of every non-ASCII character folded above.
	if strings.IndexByte(s, 0xef) < 0 && strings.IndexByte(s, 0xe3) < 0 && strings.IndexByte(s, 0xc2) < 0 && strings.IndexByte(s, 0xe2) < 0 {
		return s
	}
	return strings.Map(foldASCII, s)
}

// Matches arrive in order. Walk once instead of allocating a per-byte
// translation table for each long request.
type rawOffsets struct {
	raw             string
	pos, normalized int
	identity        bool
}

func (m *rawOffsets) next(at int) int {
	if m.identity {
		return at
	}
	for m.normalized < at && m.pos < len(m.raw) {
		r, n := utf8.DecodeRuneInString(m.raw[m.pos:])
		m.pos += n
		m.normalized += utf8.RuneLen(foldASCII(r))
	}
	return m.pos
}

var (
	bearerLiteral      = regexp.MustCompile(`(?i)\bbearer[\t ]+[a-z0-9._~+/=-]{8,}`)
	assignedCredential = regexp.MustCompile(`(?i)\b((?:[a-z0-9]+[-_])*(?:api[-_]?key|access[-_]?token|refresh[-_]?token|auth[-_]?token|client[-_]?secret|secret[-_]?key|password|passwd|credential))["']?[ \t]*[:=][ \t]*["']?([a-z0-9/+=_~!$%^-]{12,})`)
)

// Magpie intentionally treats some example-looking strings as public.
// In an explicit authorization or credential assignment, require a block
// even if the literal looks like a demonstration token.
func hasCredentialLiteral(s string) bool {
	if len(s) < 12 {
		return false
	}
	text := foldHeaderWidth(s)
	if strings.ContainsAny(text, "\u200b\u200c\u200d\ufeff\u2060") {
		text = strings.Map(func(r rune) rune {
			switch r {
			case 0x200b, 0x200c, 0x200d, 0xfeff, 0x2060:
				return -1
			}
			return r
		}, text)
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "bearer") && bearerLiteral.MatchString(text) {
		return true
	}
	if !strings.ContainsAny(text, "=:") {
		return false
	}
	if !strings.Contains(lower, "key") && !strings.Contains(lower, "token") && !strings.Contains(lower, "pass") && !strings.Contains(lower, "secret") && !strings.Contains(lower, "credential") {
		return false
	}
	for i, m := range assignedCredential.FindAllStringSubmatch(text, 2049) {
		if i == 2048 || magpie.SecretName(m[1]) {
			return true
		}
	}
	return false
}
