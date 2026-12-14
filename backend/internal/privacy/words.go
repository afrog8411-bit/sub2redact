package privacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// Load once at startup. A policy file never becomes part of the public settings.
func NewConfiguredEngine(detect func(string) ([]string, error), file string) (*Engine, error) {
	e := NewEngine(detect)
	if file == "" {
		return e, nil
	}
	invalid := errors.New("invalid privacy word list")
	f, err := os.Open(file)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || !utf8.Valid(raw) {
		return nil, invalid
	}
	var entries []struct {
		UserID int64    `json:"user_id"`
		Words  []string `json:"words"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&entries) != nil || len(entries) == 0 || d.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	e.words = make(map[int64][]string, len(entries))
	for _, entry := range entries {
		if entry.UserID <= 0 || e.words[entry.UserID] != nil || len(entry.Words) == 0 || len(entry.Words) > 128 {
			return nil, invalid
		}
		for _, w := range entry.Words {
			if utf8.RuneCountInString(w) < 2 || len(w) > 128 || strings.TrimSpace(w) != w || strings.Contains(w, markerStart) {
				return nil, invalid
			}
		}
		e.words[entry.UserID] = entry.Words
	}
	return e, nil
}
