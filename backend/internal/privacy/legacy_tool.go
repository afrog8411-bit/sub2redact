package privacy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
)

// ErrLegacyToolHistory means the client must resend complete history with
// original tool argument values from its trusted local records.
var ErrLegacyToolHistory = fmt.Errorf("%w: resend complete history with original tool arguments", ErrUnsupported)

var legacyToolTag = regexp.MustCompile(`^\[\[SR:[0-9a-f]{32}\]\]$`)

// RC10 used a random process key. A restart loses that key, so even a
// plausible plaintext in the request is insufficient without an exact MAC.
// Index only independently detected values, before masking mutates tokens.
// The caller also checks that the corresponding new tag was actually used.
func (p *scanner) legacyCandidates() map[string]string {
	if len(p.scope) == 0 {
		return nil
	}
	tags := make(map[string]string, len(p.tokens))
	h := hmac.New(sha256.New, p.scope)
	for value, tag := range p.tokens {
		h.Reset()
		h.Write([]byte(value))
		old := "[[SR:" + hex.EncodeToString(h.Sum(nil)[:16]) + "]]"
		if _, exists := tags[old]; exists {
			return nil
		}
		tags[old] = tag
	}
	return tags
}
