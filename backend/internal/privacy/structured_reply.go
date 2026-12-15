package privacy

import (
	"encoding/json"
	"strings"
)

// Embedded JSON is a second syntax layer inside visible completion text.
// Track each SSE output separately and keep no text between fragments here.
type innerJSON struct {
	stack               []byte
	prev                byte
	quoted, key, escape bool
}

func (w *Writer) restoreJSONText(s string, index int64, fragment, final bool, budget int) (string, error) {
	if !fragment && !json.Valid([]byte(s)) {
		return s, nil
	}
	var state innerJSON
	if fragment {
		if w.jsonStreams == nil {
			w.jsonStreams = make(map[int64]innerJSON)
		}
		if _, ok := w.jsonStreams[index]; !ok && len(w.jsonStreams) >= 128 {
			return "", errReplyLimit
		}
		state = w.jsonStreams[index]
	}
	const width = len(markerStart) + 32 + 2
	var out strings.Builder
	start := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		if state.quoted {
			switch {
			case state.escape:
				state.escape = false
			case b == '\\':
				state.escape = true
			case b == '"':
				state.quoted = false
				state.prev = '"'
			case !state.key && b == '[' && len(s)-i >= width && strings.HasPrefix(s[i:], markerStart):
				token := s[i : i+width]
				original, ok := w.x.values[token]
				if !ok {
					continue
				}
				encoded, ok := w.escapedValues[token]
				if !ok {
					raw, _ := json.Marshal(original)
					encoded = string(raw[1 : len(raw)-1])
					if w.escapedValues == nil {
						w.escapedValues = make(map[string]string)
					}
					w.escapedValues[token] = encoded
				}
				if out.Len()+i-start+len(encoded) > budget {
					return "", errReplyLimit
				}
				out.WriteString(s[start:i])
				out.WriteString(encoded)
				i += width - 1
				start = i + 1
			}
			continue
		}
		switch b {
		case ' ', '\n', '\r', '\t':
			continue
		case '{', '[':
			if len(state.stack) >= 128 {
				return "", errReplyLimit
			}
			state.stack = append(state.stack, b)
		case '}', ']':
			if len(state.stack) == 0 || (state.stack[len(state.stack)-1] == '{') != (b == '}') {
				return "", errReplyInvalid
			}
			state.stack = state.stack[:len(state.stack)-1]
		case '"':
			state.quoted = true
			state.key = len(state.stack) > 0 && state.stack[len(state.stack)-1] == '{' && (state.prev == '{' || state.prev == ',')
		}
		state.prev = b
	}
	if fragment {
		if final {
			delete(w.jsonStreams, index)
		} else {
			w.jsonStreams[index] = state
		}
	}
	if start == 0 {
		return s, nil
	}
	if out.Len()+len(s)-start > budget {
		return "", errReplyLimit
	}
	out.WriteString(s[start:])
	return out.String(), nil
}
