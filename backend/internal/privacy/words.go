package privacy

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// Load once at startup. A policy file never becomes part of the public settings.
func NewConfiguredEngine(detect func(string) ([]string, error), file string) (*Engine, error) {
	e := NewEngine(detect)
	if file == "" {
		return e, nil
	}
	invalid := errors.New("invalid privacy word list")
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, invalid
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || !utf8.Valid(raw) || !gjson.ValidBytes(raw) {
		return nil, invalid
	}
	entries := gjson.ParseBytes(raw)
	if !entries.IsArray() {
		return nil, invalid
	}
	// A duplicate or case-variant user_id must never reassign a dictionary.
	// Parse the integer from the original bytes without float64 conversion.
	e.words = make(map[int64][]string)
	e.policies = make(map[int64]scopedRules)
	valid := true
	entries.ForEach(func(_, entry gjson.Result) bool {
		fields, err := object(entry)
		cfg, ok := parseScopedRules(fields)
		if err != nil || !ok || fields["user_id"].Type != gjson.Number || (fields["words"].Exists() && !fields["words"].IsArray()) {
			valid = false
			return false
		}
		id, err := strconv.ParseInt(fields["user_id"].Raw, 10, 64)
		_, duplicate := e.policies[id]
		if err != nil || id <= 0 || duplicate {
			valid = false
			return false
		}
		var words []string
		fields["words"].ForEach(func(_, value gjson.Result) bool {
			w := value.Str
			if value.Type != gjson.String || len(words) >= 128 || len(w) > 128 || utf8.RuneCountInString(w) < 2 ||
				strings.TrimSpace(w) != w || containsMarker(w) || strings.ContainsRune(w, utf8.RuneError) {
				valid = false
				return false
			}
			words = append(words, strings.Clone(w))
			return true
		})
		if !valid || (fields["words"].Exists() && len(words) == 0) {
			valid = false
			return false
		}
		e.words[id] = words
		e.policies[id] = cfg
		return true
	})
	if !valid || len(e.words) == 0 {
		return nil, invalid
	}
	return e, nil
}
