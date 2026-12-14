package privacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Writer sits between Ops capture and the client. It never writes restored
// content back into the handler's input slices or any shared capture buffer.
type Writer struct {
	gin.ResponseWriter
	x     *Exchange
	buf   []byte
	tails map[int64]string
	err   error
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
	w.WriteHeaderNow()
	n := len(p)
	sse := strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream")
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
	frame, _ := json.Marshal(gin.H{"object": "chat.completion.chunk", "choices": []gin.H{{"index": index, "delta": gin.H{"content": part}, "finish_reason": nil}}})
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
		if !root.Get("error").Exists() && root.Get("choices").IsArray() {
			var out bytes.Buffer
			pos := 0
			root.Get("choices").ForEach(func(_, choice gjson.Result) bool {
				field := "message.content"
				if sse {
					field = "delta.content"
				}
				text := choice.Get(field)
				index := choice.Get("index").Int()
				final := choice.Get("finish_reason").Type == gjson.String
				if text.Type != gjson.String {
					if sse && final && w.tails[index] != "" {
						w.flushTail(index, w.tails[index])
					}
					return w.err == nil
				}
				if index < 0 || index >= 128 {
					return true
				}
				s := text.Str
				if sse {
					s = w.partial(index, s, final)
				}
				s = w.x.Restore(s)
				if s == text.Str {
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
	n, err := w.ResponseWriter.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	w.err = err
	return err
}

// Keep only a suffix that might be the start of a marker for this request.
func (w *Writer) partial(index int64, s string, final bool) string {
	s = w.tails[index] + s
	delete(w.tails, index)
	if !final {
		const width = len(markerStart) + 32 + 2
		for i := max(0, len(s)-width+1); i < len(s); i++ {
			if s[i] != '[' {
				continue
			}
			piece := s[i:]
			if !strings.HasPrefix(piece, markerStart) && !strings.HasPrefix(markerStart, piece) {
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
