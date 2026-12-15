package privacy

import (
	"github.com/tidwall/gjson"
)

// Use protocol-shaped errors only. Never include provider message, body,
// request-id, arbitrary event metadata or partially accumulated JSON.
func (w *Writer) safeFailure(stream bool) []byte {
	const failure = `{"type":"upstream_error","message":"Upstream request failed"}`
	var wire string
	switch ProtocolFamily(w.x.Protocol) {
	case "messages":
		wire = `{"type":"error","error":` + failure + `}`
		if stream {
			wire = "event: error\ndata: " + wire + "\n\n"
		}
	case "responses":
		wire = `{"error":` + failure + `}`
		if !stream && w.Status() < 400 {
			wire = `{"status":"failed","error":` + failure + `}`
		}
		if stream {
			wire = "event: error\ndata: " + `{"type":"error","code":"upstream_error","message":"Upstream request failed"}` + "\n\n"
		}
	default:
		wire = `{"error":` + failure + `}`
		if stream {
			wire = "data: " + wire + "\n\n"
		}
	}
	return []byte(wire)
}

// Inspect all occurrences, including an error shadowed by a duplicate key.
// Do not descend into tool arguments or generated content.
func failureEnvelope(root gjson.Result, event string) bool {
	if event == "error" || event == "response.failed" {
		return true
	}
	if !root.IsObject() {
		return false
	}
	failed := false
	check := func(k, v gjson.Result) bool {
		switch k.Str {
		case "error":
			failed = v.Type != gjson.Null
		case "status", "finish_reason":
			failed = v.Str == "failed" || v.Str == "error"
		case "type":
			failed = v.Str == "error" || v.Str == "response.failed"
		}
		return !failed
	}
	root.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "response":
			if v.IsObject() {
				v.ForEach(check)
			}
		case "choices":
			if v.IsArray() {
				v.ForEach(func(_, c gjson.Result) bool {
					if c.IsObject() {
						c.ForEach(check)
					}
					return !failed
				})
			}
		default:
			check(k, v)
		}
		return !failed
	})
	return failed
}
