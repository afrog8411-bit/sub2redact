package privacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Writer sits between Ops capture and the client. It never writes restored
// content back into the handler's input slices or any shared capture buffer.
type Writer struct {
	gin.ResponseWriter
	x               *Exchange
	buf             []byte
	tails           map[int64]string
	jsonDone        bool
	depth           int
	quoted, escaped bool
	// Native streams require event names and monotonic sequence numbers. Keep
	// original lines until it is clear whether their trailing text is a marker.
	pending  []byte
	offsets  map[int64]int
	literals map[int]string
	err      error
}

const maxReply = 8 << 20

func NewWriter(dst gin.ResponseWriter) *Writer { return &Writer{ResponseWriter: dst} }
func (w *Writer) Bind(x *Exchange)             { w.x = x }
func (w *Writer) transform() bool {
	if !w.x.Active() || w.Status() < 200 || w.Status() >= 300 {
		return false
	}
	if enc := w.Header().Get("Content-Encoding"); enc != "" && enc != "identity" {
		return false
	}
	media, _, _ := strings.Cut(w.Header().Get("Content-Type"), ";")
	return media == "application/json" || media == "text/event-stream"
}
func (w *Writer) WriteHeaderNow() {
	if w.x.Active() {
		w.Header().Del("Content-Length")
	}
	w.ResponseWriter.WriteHeaderNow()
}
func (w *Writer) Flush()                            { w.WriteHeaderNow(); w.ResponseWriter.Flush() }
func (w *Writer) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *Writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if !w.transform() {
		return w.ResponseWriter.Write(p)
	}
	n := len(p)
	sse := strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream")
	if !sse {
		if w.jsonDone {
			if len(bytes.TrimSpace(p)) == 0 {
				return n, nil
			}
			w.err = errors.New("unexpected data after JSON reply")
			return 0, w.err
		}
		if len(w.buf)+n > maxReply {
			w.err = errors.New("privacy response buffer limit")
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
		if w.depth == 0 && !w.quoted && len(bytes.TrimSpace(w.buf)) > 0 && gjson.ValidBytes(w.buf) {
			if err := w.drain(false); err != nil {
				return 0, err
			}
			w.jsonDone = true
			w.ResponseWriter.Flush()
		}
		return n, nil
	}
	w.WriteHeaderNow()
	for len(p) > 0 {
		i := -1
		if sse {
			i = bytes.IndexByte(p, '\n')
		}
		size := len(p)
		if i >= 0 {
			size = i + 1
		}
		if len(w.buf)+size > maxReply {
			w.err = errors.New("privacy response buffer limit")
			return 0, w.err
		}
		w.buf = append(w.buf, p[:size]...)
		p = p[size:]
		if i >= 0 {
			if err := w.drain(true); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (w *Writer) Finish() error {
	if len(w.buf) > 0 && w.err == nil {
		w.drain(strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream"))
	}
	if w.err == nil {
		w.flushTails()
	}
	if w.err == nil {
		w.emit(nil)
	}
	w.pending = nil
	w.literals = nil
	w.offsets = nil
	w.buf = nil
	w.tails = nil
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

func (w *Writer) drain(sse bool) error {
	line := w.buf
	w.buf = w.buf[:0]
	payload := line
	if sse {
		if bytes.HasPrefix(line, []byte("data:")) {
			payload = line[5:]
			if bytes.Equal(bytes.TrimSpace(payload), []byte("[DONE]")) {
				w.flushTails()
				if w.err != nil {
					return w.err
				}
			}
		} else {
			payload = nil
		}
	}
	if len(payload) > 0 && gjson.ValidBytes(payload) {
		root := gjson.ParseBytes(payload)
		if root.Get("error").Type == gjson.Null && root.Get("type").Str != "error" {
			var out bytes.Buffer
			pos := 0
			w.visibleText(root, sse, func(text gjson.Result, index int64, fragment, final bool) bool {
				if text.Type != gjson.String {
					return true
				}
				s := text.Str
				if fragment {
					s = w.partial(index, s, final)
				}
				s = w.x.Restore(s)
				if s == text.Str && w.tails[index] == "" {
					return true
				}
				start := len(line) - len(payload) + text.Index
				end := start + len(text.Raw)
				if start < pos || end > len(line) || string(line[start:end]) != text.Raw {
					return true
				}
				encoded, _ := json.Marshal(s)
				out.Write(line[pos:start])
				out.Write(encoded)
				if fragment && w.tails[index] != "" && (w.x.Protocol == "messages" || w.x.Protocol == "responses") {
					if w.offsets == nil {
						w.offsets = make(map[int64]int)
					}
					w.offsets[index] = len(w.pending) + out.Len() - 1
				}
				pos = end
				return out.Len() <= maxReply
			})
			if w.err != nil {
				return w.err
			}
			if pos > 0 {
				out.Write(line[pos:])
				line = out.Bytes()
			}
		}
	}
	if len(line) > maxReply {
		w.err = errors.New("privacy restored response limit")
		return w.err
	}
	if !sse && !w.ResponseWriter.Written() {
		w.Header().Set("Content-Length", strconv.Itoa(len(line)))
	}
	return w.emit(line)
}

func (w *Writer) emit(line []byte) error {
	if len(w.offsets) > 0 {
		if len(w.pending)+len(line) > maxReply {
			w.err = errors.New("privacy pending stream limit")
			return w.err
		}
		w.pending = append(w.pending, line...)
		return nil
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
				if item.Get("type").Str == kind {
					ok = plain(item.Get("text"))
				}
				return ok
			})
		}
		return ok
	}
	message := func(item gjson.Result) bool {
		if item.Get("type").Str != "message" {
			return true
		}
		return blocks(item.Get("content"), "output_text")
	}
	response := func(r gjson.Result) {
		if r.Get("error").Type != gjson.Null || r.Get("status").Str == "failed" {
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
			if root.Get("part.type").Str == "output_text" {
				plain(root.Get("part.text"))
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
			blocks(root.Get("message.content"), "text")
		case "content_block_start":
			if root.Get("content_block.type").Str == "text" {
				visit(root.Get("content_block.text"), index, true, false)
			}
		case "content_block_delta":
			if root.Get("delta.type").Str == "text_delta" {
				visit(root.Get("delta.text"), index, true, false)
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
			if !sse {
				return plain(choice.Get("message.content"))
			}
			index := choice.Get("index").Int()
			if index < 0 || index >= 128 {
				return true
			}
			final := choice.Get("finish_reason").Type == gjson.String
			text := choice.Get("delta.content")
			if final && text.Type != gjson.String {
				w.endPart(index)
			}
			return w.err == nil && visit(text, index, true, final)
		})
	}
}
func (w *Writer) endPart(index int64) {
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
		const width = len(markerStart) + 32 + 2
		for i := max(0, len(s)-width+1); i < len(s); i++ {
			if s[i] != '[' {
				continue
			}
			piece := s[i:]
			if !strings.HasPrefix(markerStart, piece) && (!strings.HasPrefix(piece, markerStart) || strings.Contains(piece[len(markerStart):], "[")) {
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
