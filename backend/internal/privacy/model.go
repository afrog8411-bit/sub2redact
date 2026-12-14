package privacy

import (
	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"strings"
)

const maxGuardText = 8 << 10

// LoadModel loads the SHA256-pinned local AstrLink Guard model on CPU.
func LoadModel(dir string) (func(string) ([]string, error), error) {
	m, err := magpie.LoadGuard(dir)
	if err != nil {
		return nil, err
	}
	return guardDetector(m.Find), nil
}

func guardDetector(find func(string) []magpie.Span) func(string) ([]string, error) {
	slots := make(chan struct{}, 2)
	return func(text string) (out []string, err error) {
		if len(text) > maxGuardText {
			return nil, ErrUnavailable
		}
		select {
		case slots <- struct{}{}:
		default:
			return nil, ErrUnavailable
		}
		defer func() {
			<-slots
			if recover() != nil {
				out, err = nil, ErrUnavailable
			}
		}()
		phones := phoneRanges(text)
		// Merge ordered spans. A labelled mobile may have been split across
		// phone and card tokens by the model. Never override a secret span.
		emitPhone := func() { m := phones[0]; out = append(out, text[m[0]:m[1]]); phones = phones[1:] }
		for _, s := range find(text) {
			for len(phones) > 0 && phones[0][1] <= s.Start {
				emitPhone()
			}
			if len(phones) > 0 && s.Start >= phones[0][0] && s.End <= phones[0][1] && (s.Label == "phone" || s.Label == "payment_card" || s.Label == "account") {
				continue
			}
			switch s.Label {
			case "common_secret", "payment_card", "account":
				return nil, ErrBlocked
			case "private_person", "private_address", "phone", "email":
				value := text[s.Start:s.End]
				if s.Label == "private_address" {
					if strings.HasSuffix(value, "附近") {
						value = strings.TrimSuffix(value, "附近")
					} else if strings.HasSuffix(value, "附") && strings.HasPrefix(text[s.End:], "近") {
						value = strings.TrimSuffix(value, "附")
					}
				}
				if value != "" {
					out = append(out, value)
				}
			}
		}
		for len(phones) > 0 {
			emitPhone()
		}
		return out, nil
	}
}
