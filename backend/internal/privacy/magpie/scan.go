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
