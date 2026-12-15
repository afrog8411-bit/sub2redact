package privacy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func checkMediaWire(t *testing.T, protocol, media, wire, want string) {
	t.Helper()
	w, r := replyWriter(media)
	w.x.Protocol = protocol
	for len(wire) > 0 {
		n := min(len(wire), 65537)
		_, err := w.WriteString(wire[:n])
		require.NoError(t, err)
		wire = wire[n:]
	}
	require.NoError(t, w.Finish())
	if r.Body.String() != want && len(want) > 4096 {
		t.Fatalf("large response changed unexpectedly: got %d bytes, want %d", r.Body.Len(), len(want))
	}
	require.Equal(t, want, r.Body.String())
}

func TestPrivacyMediaImage(t *testing.T) {
	encoded, _ := json.Marshal(replyValue)
	for _, protocol := range []string{"image_generation", "image_edit"} {
		body := fmt.Sprintf(`{"data":[{"url":"%[1]s","b64_json":"%[1]s","revised_prompt":"%[1]s"},{"revised_prompt":"%[1]s","revised_prompt":"other"}],"prompt":"%[1]s"}`, replyTag)
		restore := func(s string) string {
			return strings.Replace(s, `"revised_prompt":"`+replyTag+`"`, `"revised_prompt":`+string(encoded), 1)
		}
		checkMediaWire(t, protocol, "application/json", body, restore(body))
		frame := fmt.Sprintf("event: %[1]s.completed\r\ndata: "+`{"type":"%[1]s.completed","b64_json":"%[2]s","revised_prompt":"%[2]s"}`+"\r\n\r\n", protocol, replyTag)
		partial := strings.ReplaceAll(frame, ".completed", ".partial_image")
		checkMediaWire(t, protocol, "text/event-stream", partial+frame, partial+restore(frame))
	}
}
func TestPrivacyMediaLarge(t *testing.T) {
	encoded, _ := json.Marshal(replyValue)
	data := strings.Repeat("A", maxReply)
	item := `{"b64_json":"` + data + `","revised_prompt":"` + replyTag + `"}`
	body := `{"data":[` + item + `]}`
	frame := "data: " + `{"type":"image_edit.completed",` + item[1:] + "\n\n"
	restore := func(s string) string { return strings.Replace(s, `"`+replyTag+`"`, string(encoded), 1) }
	checkMediaWire(t, "image_generation", "application/json", body, restore(body))
	checkMediaWire(t, "image_edit", "text/event-stream", frame, restore(frame))
}
func TestPrivacyMediaGemini(t *testing.T) {
	encoded, _ := json.Marshal(replyValue)
	body := fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":"%[1]s","thoughtSignature":"%[1]s"},{"inlineData":{"data":"%[1]s"}},{"functionCall":{"args":{"text":"%[1]s"}}},{"thought":true,"text":"%[1]s"},{"text":"%[1]s","text":"other"}]}},{"content":{"role":"user","parts":[{"text":"%[1]s"}]}}]}`, replyTag)
	checkMediaWire(t, "gemini", "application/json", body, strings.Replace(body, `"`+replyTag+`"`, string(encoded), 1))
	frame := func(i int, text string) string {
		return fmt.Sprintf("data: "+`{"candidates":[{"index":%d,"content":{"parts":[{"text":%s}]}}]}`+"\n\n", i, text)
	}
	quote := func(s string) string { return `"` + s + `"` }
	a, b := quote(replyTag[:8]), quote(replyTag[8:])
	checkMediaWire(t, "gemini", "text/event-stream", frame(0, a)+frame(1, a)+frame(0, b), frame(0, `""`)+frame(1, a)+frame(0, string(encoded)))
	boundary := strings.Replace(frame(0, a), "}]", `},{"functionCall":{"args":{}}},{"text":`+b+"}]", 1)
	checkMediaWire(t, "gemini", "text/event-stream", boundary, boundary)
	terminal := strings.Replace(frame(0, a), `"index":0`, `"index":0,"finishReason":"STOP"`, 1)
	checkMediaWire(t, "gemini", "text/event-stream", terminal, terminal)
}
