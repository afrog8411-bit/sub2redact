package privacy

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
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

type contextDetector func(context.Context, string) ([]string, error)

// NewGatewayEngine loads local resources once. The immutable model is shared,
// with cancellation and restoration scoped to the current HTTP request.
func NewGatewayEngine(dir, file string) (*Engine, error) {
	engine, err := NewConfiguredEngine(nil, file)
	if err != nil || dir == "" {
		return engine, err
	}
	m, err := magpie.LoadGuard(dir)
	if err != nil {
		return nil, err
	}
	engine.detect = memoizedGuard(guardContextDetector(m.FindContext))
	return engine, nil
}

func guardDetector(find func(string) []magpie.Span) func(string) ([]string, error) {
	run := guardContextDetector(func(_ context.Context, s string) ([]magpie.Span, error) { return find(s), nil })
	return func(s string) ([]string, error) { return run(context.Background(), s) }
}

func guardContextDetector(find func(context.Context, string) ([]magpie.Span, error)) contextDetector {
	admission := newGuardAdmission()
	return func(ctx context.Context, text string) (out []string, err error) {
		if len(text) > maxGuardText || !admission.acquire(ctx) {
			return nil, ErrUnavailable
		}
		defer func() {
			admission.release()
			if recover() != nil {
				out, err = nil, ErrUnavailable
			}
		}()
		phones := phoneRanges(text)
		kinds, _ := ctx.Value(modelKindsKey{}).(map[string]string)
		// Merge ordered spans. A labelled mobile may have been split across
		// phone and card tokens by the model. Never override a secret span.
		emitPhone := func() { m := phones[0]; out = append(out, text[m[0]:m[1]]); phones = phones[1:] }
		spans, err := find(ctx, text)
		if err != nil || ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		for _, s := range spans {
			for len(phones) > 0 && phones[0][1] <= s.Start {
				emitPhone()
			}
			if irrelevantModelSpan(text, s) {
				continue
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
					value = trimModelAddress(text, s.Start, s.End)
				}
				if value != "" {
					if kinds != nil {
						switch s.Label {
						case "private_person":
							kinds[value] = "PERSON"
						case "private_address":
							kinds[value] = "ADDRESS"
						case "phone":
							kinds[value] = "PHONE"
						case "email":
							kinds[value] = "EMAIL"
						}
					}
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
