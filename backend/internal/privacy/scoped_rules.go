package privacy

import (
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/tidwall/gjson"
)

type scopedRules struct {
	anyCase, whole bool
	rules          []magpie.Rule
	kinds          map[string]bool
}

func parseScopedRules(fields map[string]gjson.Result) (scopedRules, bool) {
	var p scopedRules
	for key, v := range fields {
		switch key {
		case "user_id", "words":
		case "words_any_case", "words_whole":
			if !fields["words"].Exists() || (v.Type != gjson.True && v.Type != gjson.False) {
				return p, false
			}
			if key == "words_any_case" {
				p.anyCase = v.Bool()
			} else {
				p.whole = v.Bool()
			}
		case "kinds":
			kinds, err := object(v)
			if err != nil || len(kinds) == 0 {
				return p, false
			}
			p.kinds = make(map[string]bool)
			for k, on := range kinds {
				if on.Type != gjson.True {
					return p, false
				}
				switch k {
				case "home", "userhost", "ip", "bucket":
					p.kinds[k] = true
				default:
					return p, false
				}
			}
		case "rules":
			if !v.IsArray() {
				return p, false
			}
			var rules []magpie.Rule
			for _, raw := range v.Array() {
				f, err := object(raw)
				if err != nil || len(rules) >= magpie.MaxRules {
					return p, false
				}
				for k, s := range f {
					if (k != "kind" && k != "prefix" && k != "regex") || s.Type != gjson.String || strings.ContainsRune(s.Str, utf8.RuneError) {
						return p, false
					}
				}
				rules = append(rules, magpie.Rule{Kind: strings.Clone(f["kind"].Str), Prefix: strings.Clone(f["prefix"].Str), Regex: strings.Clone(f["regex"].Str)})
			}
			checked, err := magpie.CheckRules(rules)
			if err != nil || len(checked) == 0 || len(checked) != len(rules) {
				return p, false
			}
			p.rules = checked
		default:
			return p, false
		}
	}
	return p, fields["words"].Exists() || len(p.kinds) > 0 || len(p.rules) > 0
}

func (p *scanner) scanScoped(text string) error {
	cfg := p.policy
	if len(cfg.rules) > 0 && magpie.HasSecret(text, cfg.rules) {
		return ErrBlocked
	}
	if len(cfg.kinds) > 0 {
		if err := magpie.VisitExtra(text, cfg.kinds, func(v string) error { return p.rememberKind("TERM", v) }); err != nil {
			return err
		}
	}
	if cfg.whole || cfg.anyCase {
		return magpie.VisitWords(text, p.words, cfg.anyCase, cfg.whole, func(v string) error {
			if cfg.whole && p.tokens[v] == "" {
				if p.wholeOnly == nil {
					p.wholeOnly = make(map[string]bool)
				}
				p.wholeOnly[v] = true
			}
			return p.remember(v)
		})
	}
	// Legacy dictionaries use literal substring matches, including two-byte terms.
	for _, term := range p.words {
		if strings.Contains(text, term) {
			if err := p.remember(term); err != nil {
				return err
			}
		}
	}
	return nil
}

// The second pass reuses values across fields. Use Magpie's wholeWord
// boundary here only for terms that no other detector independently found.
func (p *scanner) allowedOccurrence(s string, start int, value string) bool {
	if !p.wholeOnly[value] {
		return true
	}
	return magpie.WholeWord(s, start, start+len(value))
}
