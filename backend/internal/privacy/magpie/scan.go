// Package magpie limits access to Magpie's scan-only entry point. Do not use
// Mask, Restore or Drawn here: those use process-wide value mappings.
package magpie

import "github.com/Wei-Shaw/sub2api/internal/privacy/magpie/internal/redact"

func ScopedTag(scope []byte, kind, value string) string {
	return redact.ScopedTag(scope, kind, value)
}

func Scan(text string, visit func(start, end int, kind string) error) error {
	for _, hit := range redact.Places(text, redact.Options{Personal: true, Secrets: true}) {
		if err := visit(hit.Start, hit.End, hit.Hit.Kind); err != nil {
			return err
		}
	}
	return nil
}

func VisitChineseNames(text string, visit func(string) error) error {
	return redact.VisitChineseNames(text, visit)
}
func VisitChineseNameSpans(text string, visit func(start, end int) error) error {
	return redact.VisitChineseNameSpans(text, visit)
}
func IsFullName(s string) bool           { return redact.IsFullName(s) }
func FullNameStarts(s string) (int, int) { return redact.FullNameStarts(s) }
func SecretName(s string) bool           { return redact.SecretName(s) }

type Rule = redact.Rule

const MaxRules = redact.MaxRules

func CheckRules(in []Rule) ([]Rule, error) { return redact.CheckRules(in) }

// Run independently from personal data and words so even "EMAIL" as a
// custom rule name cannot turn a credential into a restorable value.
func HasSecret(text string, rules []Rule) bool {
	return len(redact.Places(text, redact.Options{Secrets: true, Rules: rules})) > 0
}

func VisitExtra(text string, kinds map[string]bool, visit func(string) error) error {
	for _, h := range redact.Places(text, redact.Options{Personal: true, Kinds: kinds}) {
		switch h.Hit.Kind {
		case "USERNAME", "HOSTNAME", "IP", "BUCKET":
			if err := visit(text[h.Start:h.End]); err != nil {
				return err
			}
		}
	}
	return nil
}

func VisitWords(text string, words []string, anyCase, whole bool, visit func(string) error) error {
	// Magpie skips texts shorter than three bytes. A trailing space keeps
	// both boundaries unchanged for an otherwise valid two-byte term.
	if len(text) == 2 {
		text += " "
	}
	for _, h := range redact.Places(text, redact.Options{Words: words, WordsAnyCase: anyCase, WordsWhole: whole}) {
		if err := visit(text[h.Start:h.End]); err != nil {
			return err
		}
	}
	return nil
}

func WholeWord(text string, start, end int) bool { return redact.WholeWord(text, start, end) }

// ScrubDiagnostic irreversibly removes recognized credentials. Do not use
// this as permission to log protected content.
func ScrubDiagnostic(s string) string { return redact.Scrub(s) }
