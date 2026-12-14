package privacy

import "github.com/Wei-Shaw/sub2api/internal/privacy/magpie"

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
		for _, s := range find(text) {
			switch s.Label {
			case "common_secret", "payment_card", "account":
				return nil, ErrBlocked
			case "private_person", "private_address", "phone", "email":
				out = append(out, text[s.Start:s.End])
			}
		}
		return out, nil
	}
}
