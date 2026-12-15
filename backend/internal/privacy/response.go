package privacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Writer sits between Ops capture and the client. It never writes restored
// content back into the handler's input slices or any shared capture buffer.
type Writer struct {
	gin.ResponseWriter
	upstreamFailure func() bool
	failureSent     bool
	x               *Exchange
	buf             []byte
	tails           map[int64]string
	jsonDone        bool
	jsonStreams     map[int64]innerJSON
	escapedValues   map[string]string
	depth           int
	quoted, escaped bool
	stream          bool
	lineStart, scan int
	// Native streams require event names and monotonic sequence numbers. Keep
	// original lines until it is clear whether their trailing text is a marker.
	pending  []byte
	offsets  map[int64]int
	literals map[int]string
	err      error
}

const maxReply = 8 << 20

// A 20 MiB image can appear twice in one frame (base64 and a data URL).
// Keep expansion of restored text separately bounded by maxReply.
func (w *Writer) replyLimit() int {
	if w.x != nil {
		switch w.x.Protocol {
		case "image_generation", "image_edit", "gemini":
			return 64 << 20
		}
	}
	return maxReply
}

var (
	errReplyEncoding = errors.New("unsupported privacy response encoding")
	errReplyInvalid  = errors.New("invalid privacy response")
	errReplyLimit    = errors.New("privacy response limit")
)

func NewWriter(dst gin.ResponseWriter) *Writer { return &Writer{ResponseWriter: dst} }
func (w *Writer) Bind(x *Exchange)             { w.x = x }

// GuardUpstreamFailure distinguishes failed provider attempts from local
// account and entitlement errors that have already been classified.
func (w *Writer) GuardUpstreamFailure(f func() bool) { w.upstreamFailure = f }

// Check before even an explicit Flush can commit a compressed response.
// A bound request is protected even when the scanner found no matches.
func (w *Writer) checkEncoding() error {
	if w.x != nil && w.err == nil {
		values := w.Header().Values("Content-Encoding")
		if len(values) > 1 || (len(values) == 1 && values[0] != "" && !strings.EqualFold(strings.TrimSpace(values[0]), "identity")) {
			w.err = errReplyEncoding
		}
	}
	return w.err
}
func (w *Writer) WriteHeaderNow() {
	if w.x != nil {
		if w.checkEncoding() != nil {
			return
		}
		w.Header().Del("Content-Length")
	}
	w.ResponseWriter.WriteHeaderNow()
}
func (w *Writer) Flush() {
	w.WriteHeaderNow()
	if w.err == nil {
		w.ResponseWriter.Flush()
	}
}
func (w *Writer) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *Writer) Write(p []byte) (int, error) {
	if err := w.checkEncoding(); err != nil {
		return 0, err
	}
	if w.x != nil && w.Status() >= 400 && w.upstreamFailure != nil && w.upstreamFailure() {
		if !w.failureSent {
			w.failureSent = true
			w.Header().Del("Content-Length")
			w.Header().Set("Content-Type", "application/json")
			if err := w.send(w.safeFailure(false)); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	}
	if w.x == nil || w.Status() < 200 || w.Status() >= 300 {
		return w.ResponseWriter.Write(p)
	}
	media, _, _ := strings.Cut(w.Header().Get("Content-Type"), ";")
	media = strings.TrimSpace(media)
	sse := strings.EqualFold(media, "text/event-stream")
	if !sse && !strings.EqualFold(media, "application/json") {
		return w.ResponseWriter.Write(p)
	}
	if !w.Written() {
		w.Header().Del("Content-Length")
	}
	n := len(p)
	if !sse {
		if w.jsonDone {
			if len(bytes.Trim(p, " \t\r\n")) == 0 {
				return n, nil
			}
			w.err = errReplyInvalid
			return 0, w.err
		}
		if n > w.replyLimit()-len(w.buf) {
			w.err = errReplyLimit
			return 0, w.err
		}
		w.buf = append(w.buf, p...)
		// Track JSON nesting incrementally so fragmented writes stay linear.
		for _, b := range p {
			if w.quoted {
				if w.escaped {
					w.escaped = false
				} else if b == '\\' {
					w.escaped = true
				} else if b == '"' {
					w.quoted = false
				}
				continue
			}
			switch b {
			case '"':
				w.quoted = true
			case '{', '[':
				w.depth++
			case '}', ']':
				w.depth--
			}
		}
		if w.depth == 0 && !w.quoted && len(bytes.Trim(p, " \t\r\n")) > 0 {
			if w.err = w.drain(w.buf, false); w.err != nil {
				return 0, w.err
			}
			w.buf = nil
			w.jsonDone = true
			w.ResponseWriter.Flush()
		}
		return n, nil
	}
	w.stream = true
	for len(p) > 0 {
		size := min(len(p), w.replyLimit()-len(w.buf))
		if size == 0 {
			w.err = errReplyLimit
			return 0, w.err
		}
		w.buf = append(w.buf, p[:size]...)
		p = p[size:]
		if w.err = w.scanEvents(false); w.err != nil {
			return 0, w.err
		}
	}
	return n, nil
}

// SSE dispatches at an empty line. A later event field or a second data
// line can change the meaning of the whole event, even across writes.
func (w *Writer) scanEvents(eof bool) error {
	for w.scan < len(w.buf) {
		i := bytes.IndexAny(w.buf[w.scan:], "\r\n")
		if i < 0 {
			w.scan = len(w.buf)
			break
		}
		i += w.scan
		next := i + 1
		if w.buf[i] == '\r' {
			if next == len(w.buf) && !eof {
				w.scan = i
				break
			}
			if next < len(w.buf) && w.buf[next] == '\n' {
				next++
			}
		}
		if i > w.lineStart {
			w.lineStart, w.scan = next, next
			continue
		}
		if err := w.drain(w.buf[:next], true); err != nil {
			return err
		}
		if next == len(w.buf) {
			w.buf = w.buf[:0]
		} else {
			w.buf = w.buf[next:]
		}
		w.lineStart, w.scan = 0, 0
	}
	return nil
}

func (w *Writer) Finish() error {
	if w.checkEncoding() == nil && w.stream {
		w.err = w.scanEvents(true)
	}
	if w.err == nil && len(w.buf) > 0 {
		w.err = errReplyInvalid
	}
	if w.err == nil {
		w.flushTails()
	}
	if w.err == nil {
		w.emit(nil)
	}
	if w.x != nil && w.err != nil {
		if !w.Written() {
			w.Header().Del("Content-Length")
			w.Header().Del("Content-Encoding")
		} else if w.stream && (w.err == errReplyInvalid || w.err == errReplyLimit || w.err == errReplyEncoding) {
			// Never replay an event or include upstream bytes in a local error.
			frame := "data: {\"error\":{\"type\":\"privacy_unavailable\",\"message\":\"privacy_unavailable\"}}\n\n"
			switch w.x.Protocol {
			case "messages":
				frame = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"privacy_unavailable\",\"message\":\"privacy_unavailable\"}}\n\n"
			case "responses":
				frame = "event: error\ndata: {\"type\":\"error\",\"code\":\"privacy_unavailable\",\"message\":\"privacy_unavailable\"}\n\n"
			}
			_, _ = w.ResponseWriter.WriteString(frame)
			w.ResponseWriter.Flush()
		}
	}
	w.pending = nil
	w.literals = nil
	w.offsets = nil
	w.buf = nil
	w.tails = nil
	w.upstreamFailure = nil
	w.escapedValues = nil
	w.jsonStreams = nil
	w.x = nil
	return w.err
}

// Emit incomplete markers as literal text before a terminal frame or EOF.
func (w *Writer) flushTails() {
	for i, part := range w.tails {
		if w.err != nil {
			return
		}
		w.flushTail(i, part)
	}
}
func (w *Writer) flushTail(index int64, part string) {
	delete(w.tails, index)
	if offset, ok := w.offsets[index]; ok {
		if w.literals == nil {
			w.literals = make(map[int]string)
		}
		w.literals[offset] = part
		delete(w.offsets, index)
		return
	}
	content := gin.H{"object": "chat.completion.chunk", "choices": []gin.H{{"index": index, "delta": gin.H{"content": part}, "finish_reason": nil}}}
	frame, _ := json.Marshal(content)
	_, w.err = w.ResponseWriter.WriteString("data: " + string(frame) + "\n\n")
}

// Replace the SSE field prefixes and metadata with JSON whitespace in a
// private copy. This joins data lines without moving any JSON string span,
// so edits can preserve the original wire bytes (including CRLF and IDs).
func eventPayload(frame []byte) ([]byte, string) {
	payload := bytes.Clone(frame)
	var event string
	for pos := 0; pos < len(frame); {
		end := bytes.IndexAny(frame[pos:], "\r\n")
		if end < 0 {
			end = len(frame) - pos
		}
		end += pos
		field := frame[pos:end]
		if pos == 0 {
			field = bytes.TrimPrefix(field, []byte("\ufeff"))
		}
		hide := end
		if value, ok := bytes.CutPrefix(field, []byte("data:")); ok {
			hide -= len(value)
		} else if value, ok := bytes.CutPrefix(field, []byte("event:")); ok {
			event = string(bytes.TrimPrefix(value, []byte(" ")))
		}
		for i := pos; i < hide; i++ {
			payload[i] = ' '
		}
		pos = end + 1
	}
	return payload, event
}

// Check the decoded expansion before Restore allocates it. A response can
// repeat the same request marker hundreds of thousands of times.
func (w *Writer) fitsReply(s string, limit int) bool {
	for {
		i := strings.Index(s, markerStart)
		if i < 0 {
			return len(s) <= limit
		}
		if i > limit {
			return false
		}
		limit -= i
		s = s[i:]
		if width := markerLen(s); width > 0 {
			if value, ok := w.x.values[s[:width]]; ok {
				limit -= len(value)
				s = s[width:]
				continue
			}
		}
		// In "{{{...", the second brace can start a valid marker.
		s = s[1:]
		limit--
	}
}

// Marshal in bounded chunks: JSON escaping can expand each byte sixfold.
func appendReplyString(out *bytes.Buffer, s string, limit int) error {
	if out.Len() > limit-2 {
		return errReplyLimit
	}
	out.WriteByte('"')
	for len(s) > 0 {
		n := min(len(s), 64<<10)
		for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
			n--
		}
		if n == 0 {
			return errReplyInvalid
		}
		part, _ := json.Marshal(s[:n])
		if len(part)-2 > limit-out.Len()-1 {
			return errReplyLimit
		}
		out.Write(part[1 : len(part)-1])
		s = s[n:]
	}
	out.WriteByte('"')
	return nil
}

// A client may use the last duplicate key whereas gjson selects the first.
// Check only fields involved in deciding what may be restored. This keeps
// the set bounded even if the upstream includes extensive custom metadata.
func restorableObject(obj gjson.Result) bool {
	return restorableRole(obj, "assistant")
}

func restorableRole(obj gjson.Result, role string) bool {
	if !obj.IsObject() {
		return false
	}
	seen := make(map[string]bool)
	ok := true
	obj.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "type":
			ok = value.Str != "error" && value.Str != "response.failed"
		case "role":
			ok = value.Str == role
		case "error":
			ok = value.Type == gjson.Null
		case "status":
			ok = value.Str != "failed" && value.Str != "error" && value.Str != "cancelled" && value.Str != "canceled"
		case "finish_reason":
			ok = value.Str != "error"
		case "choices", "message", "content", "delta", "text", "index", "content_block",
			"response", "output", "item", "part", "output_text", "output_index", "content_index",
			"data", "revised_prompt", "candidates", "parts", "finishReason", "thought":
		default:
			return true
		}
		ok = ok && !seen[key.Str]
		seen[key.Str] = true
		return ok
	})
	return ok
}

func (w *Writer) drain(line []byte, sse bool) error {
	if !utf8.Valid(line) {
		return errReplyInvalid
	}
	payload := line
	var event string
	if sse {
		payload, event = eventPayload(line)
		trimmed := bytes.Trim(payload, " \t\r\n")
		if len(trimmed) == 0 {
			return w.emit(line)
		}
		if bytes.Equal(trimmed, []byte("[DONE]")) {
			w.flushTails()
			if w.err != nil {
				return w.err
			}
			return w.emit(line)
		}
	}
	if !json.Valid(payload) {
		return errReplyInvalid
	}
	root := gjson.ParseBytes(payload)
	if failureEnvelope(root, event) {
		if sse {
			w.flushTails()
			if w.err != nil {
				return w.err
			}
		}
		line = w.safeFailure(sse)
	} else if w.x.Active() {
		if restorableObject(root) && (event == "" || event == "message" || event == root.Get("type").Str) {
			var out bytes.Buffer
			pos, remaining := 0, maxReply
			w.visibleText(root, sse, func(text gjson.Result, index int64, fragment, final bool) bool {
				if text.Type != gjson.String {
					return true
				}
				s := text.Str
				if fragment {
					s = w.partial(index, s, final)
				}
				if !w.x.jsonOutput && s == text.Str && w.tails[index] == "" && !strings.Contains(s, markerStart) {
					return true
				}
				start := text.Index
				end := start + len(text.Raw)
				if start < pos || end > len(line) || string(line[start:end]) != text.Raw {
					w.err = errReplyInvalid
					return false
				}
				limit := min(w.replyLimit(), out.Len()+(start-pos)+remaining)
				budget := limit - out.Len() - (start - pos) - 2
				if w.x.jsonOutput {
					s, w.err = w.restoreJSONText(s, index, fragment, final, budget)
					if w.err != nil {
						return false
					}
				} else {
					if !w.fitsReply(s, budget) {
						w.err = errReplyLimit
						return false
					}
					s = w.x.Restore(s)
				}
				if s == text.Str && w.tails[index] == "" {
					return true
				}
				out.Write(line[pos:start])
				before := out.Len()
				if w.err = appendReplyString(&out, s, limit); w.err != nil {
					return false
				}
				remaining -= out.Len() - before
				if fragment && w.tails[index] != "" && (w.x.Protocol == "messages" || w.x.Protocol == "responses" || w.x.Protocol == "gemini") {
					if w.offsets == nil {
						w.offsets = make(map[int64]int)
					}
					w.offsets[index] = len(w.pending) + out.Len() - 1
				}
				pos = end
				return true
			})
			if w.err != nil {
				return w.err
			}
			if pos > 0 {
				if len(line)-pos > w.replyLimit()-out.Len() {
					return errReplyLimit
				}
				out.Write(line[pos:])
				line = out.Bytes()
			}
		}
	}
	if !sse && !w.ResponseWriter.Written() {
		w.Header().Set("Content-Length", strconv.Itoa(len(line)))
	}
	return w.emit(line)
}

func (w *Writer) emit(line []byte) error {
	if len(w.offsets) > 0 {
		if len(w.pending)+len(line) > w.replyLimit() {
			w.err = errReplyLimit
			return w.err
		}
		w.pending = append(w.pending, line...)
		return nil
	}
	// A Gemini finish or non-text part can close a marker in the very
	// frame that opened it. Its insertion point is then inside line.
	for offset := range w.literals {
		if offset > len(w.pending) {
			w.pending = append(w.pending, line...)
			line = nil
			break
		}
	}
	if len(w.pending) > 0 {
		offsets := make([]int, 0, len(w.literals))
		for k := range w.literals {
			offsets = append(offsets, k)
		}
		sort.Ints(offsets)
		last := 0
		for _, offset := range offsets {
			if err := w.send(w.pending[last:offset]); err != nil {
				return err
			}
			encoded, _ := json.Marshal(w.literals[offset])
			if err := w.send(encoded[1 : len(encoded)-1]); err != nil {
				return err
			}
			last = offset
		}
		if err := w.send(w.pending[last:]); err != nil {
			return err
		}
		w.pending = nil
		w.literals = nil
	}
	return w.send(line)
}
func (w *Writer) send(line []byte) error {
	if len(line) == 0 {
		return nil
	}
	n, err := w.ResponseWriter.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	w.err = err
	return err
}

// Only visit explicitly visible text. Keep edits in wire order so the raw
// bytes of tool arguments, signatures, annotations and IDs stay unchanged.
func (w *Writer) visibleText(root gjson.Result, sse bool, visit func(gjson.Result, int64, bool, bool) bool) {
	plain := func(t gjson.Result) bool { return visit(t, 0, false, false) }
	blocks := func(items gjson.Result, kind string) bool {
		ok := true
		if items.IsArray() {
			items.ForEach(func(_, item gjson.Result) bool {
				if item.Get("type").Str == kind && restorableObject(item) {
					ok = plain(item.Get("text"))
				}
				return ok
			})
		}
		return ok
	}
	message := func(item gjson.Result) bool {
		if item.Get("type").Str != "message" || !restorableObject(item) {
			return true
		}
		return blocks(item.Get("content"), "output_text")
	}
	response := func(r gjson.Result) {
		if sse && !restorableObject(r) {
			return
		}
		r.ForEach(func(k, v gjson.Result) bool {
			if k.Str == "output_text" {
				return plain(v)
			}
			ok := true
			if k.Str == "output" && v.IsArray() {
				v.ForEach(func(_, item gjson.Result) bool { ok = message(item); return ok })
			}
			return ok
		})
	}
	typ := root.Get("type").Str
	switch w.x.Protocol {
	case "image_generation", "image_edit":
		if sse {
			if typ == w.x.Protocol+".completed" {
				plain(root.Get("revised_prompt"))
			}
			return
		}
		if data := root.Get("data"); data.IsArray() {
			data.ForEach(func(_, item gjson.Result) bool {
				return !restorableObject(item) || plain(item.Get("revised_prompt"))
			})
		}
	case "gemini":
		w.geminiVisibleText(root, sse, visit)
	case "responses":
		if !sse {
			response(root)
			return
		}
		output, content := root.Get("output_index").Int(), root.Get("content_index").Int()
		if output < 0 || output >= 1024 || content < 0 || content >= 128 {
			return
		}
		index := output*128 + content
		switch typ {
		case "response.output_text.delta":
			visit(root.Get("delta"), index, true, false)
		case "response.output_text.done":
			w.endPart(index)
			plain(root.Get("text"))
		case "response.content_part.added", "response.content_part.done":
			if typ == "response.content_part.done" {
				w.endPart(index)
			}
			if part := root.Get("part"); part.Get("type").Str == "output_text" && restorableObject(part) {
				plain(part.Get("text"))
			}
		case "response.output_item.added", "response.output_item.done":
			message(root.Get("item"))
		case "response.completed", "response.done", "response.incomplete":
			w.flushTails()
			response(root.Get("response"))
		}
	case "messages":
		if !sse {
			blocks(root.Get("content"), "text")
			return
		}
		index := root.Get("index").Int()
		if index < 0 || index >= 1024 {
			return
		}
		switch typ {
		case "message_start":
			if m := root.Get("message"); restorableObject(m) {
				blocks(m.Get("content"), "text")
			}
		case "content_block_start":
			if block := root.Get("content_block"); block.Get("type").Str == "text" && restorableObject(block) {
				visit(block.Get("text"), index, true, false)
			}
		case "content_block_delta":
			if delta := root.Get("delta"); delta.Get("type").Str == "text_delta" && restorableObject(delta) {
				visit(delta.Get("text"), index, true, false)
			}
		case "content_block_stop":
			w.endPart(index)
		case "message_stop":
			w.flushTails()
		}
	case "chat", "":
		if !root.Get("choices").IsArray() {
			return
		}
		root.Get("choices").ForEach(func(_, choice gjson.Result) bool {
			if !restorableObject(choice) {
				return true
			}
			if !sse {
				m := choice.Get("message")
				return !restorableObject(m) || plain(m.Get("content"))
			}
			index := choice.Get("index").Int()
			if index < 0 || index >= 128 {
				return true
			}
			final := choice.Get("finish_reason").Type == gjson.String
			delta := choice.Get("delta")
			if delta.Exists() && !restorableObject(delta) {
				return true
			}
			text := delta.Get("content")
			if final && text.Type != gjson.String {
				w.endPart(index)
			}
			return w.err == nil && visit(text, index, true, final)
		})
	}
}
func (w *Writer) endPart(index int64) {
	delete(w.jsonStreams, index)
	if tail := w.tails[index]; tail != "" && w.err == nil {
		w.flushTail(index, tail)
	}
}

// Keep only a suffix that might be the start of a marker for this request.
func (w *Writer) partial(index int64, s string, final bool) string {
	s = w.tails[index] + s
	delete(w.offsets, index)
	delete(w.tails, index)
	if !final {
		for i := max(0, len(s)-maxMarkerBytes+1); i < len(s); i++ {
			piece := s[i:]
			if s[i] != markerStart[0] || !markerPrefix(piece) {
				continue
			}
			if w.tails == nil {
				w.tails = make(map[int64]string)
			}
			w.tails[index] = strings.Clone(piece)
			return s[:i]
		}
	}
	return s
}

// Gemini streams can interleave candidates. Keep a split marker only across
// adjacent visible text, never across a tool call, thought or binary part.
func (w *Writer) geminiVisibleText(root gjson.Result, sse bool, visit func(gjson.Result, int64, bool, bool) bool) {
	candidates := root.Get("candidates")
	if !candidates.IsArray() {
		return
	}
	var ordinal int64
	candidates.ForEach(func(_, candidate gjson.Result) bool {
		index := ordinal
		ordinal++
		if !restorableObject(candidate) {
			return true
		}
		if raw := candidate.Get("index"); raw.Exists() {
			n, err := strconv.ParseUint(raw.Raw, 10, 7)
			if err != nil {
				return true
			}
			index = int64(n)
		}
		if index >= 128 {
			return true
		}
		content := candidate.Get("content")
		parts := content.Get("parts")
		if !restorableRole(content, "model") || !parts.IsArray() {
			if sse {
				w.endPart(index)
			}
			return w.err == nil
		}
		ok := true
		parts.ForEach(func(_, part gjson.Result) bool {
			text := part.Get("text")
			visible := text.Type == gjson.String && restorableObject(part)
			if visible {
				part.ForEach(func(k, v gjson.Result) bool {
					switch k.Str {
					case "text", "thoughtSignature", "thought_signature":
					case "thought":
						visible = v.Type == gjson.False
					default:
						visible = false
					}
					return visible
				})
			}
			if !visible {
				if sse {
					w.endPart(index)
				}
				return w.err == nil
			}
			ok = visit(text, index, sse, false)
			return ok
		})
		if sse && candidate.Get("finishReason").Str != "" {
			w.endPart(index)
		}
		return ok && w.err == nil
	})
}
