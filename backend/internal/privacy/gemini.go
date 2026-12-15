package privacy

import (
	"strings"

	"github.com/tidwall/gjson"
)

func (e *Engine) PrepareGemini(body []byte, userID, keyID int64, mode string, version int64) ([]byte, *Exchange, error) {
	x, err := e.PreparePolicy("gemini", body, userID, keyID, mode, version)
	if err != nil {
		return nil, nil, err
	}
	return x.Body, x, nil
}

// Gemini accepts protobuf JSON names and their original snake_case aliases.
// Canonicalize envelope fields only. User-defined argument and schema keys
// must remain byte-for-byte equivalent after JSON decoding.
var geminiShapes = map[string]nativeFields{
	"request": {
		"model": "id", "contents": "[]turn", "systemInstruction": "turn", "tools": "[]tools", "toolConfig": "config",
		"safetySettings": "[]safety", "generationConfig": "generation",
	},
	"count":       {"model": "id", "generateContentRequest": "request"},
	"turn":        {"role": "=user model function system", "parts": "[]part"},
	"part":        {"text": "text", "inlineData": "blob", "fileData": "remoteFile", "functionCall": "call", "functionResponse": "result"},
	"blob":        {"mimeType": "mime", "data": "base64", "displayName": "attachmentName"},
	"remoteFile":  {"mimeType": "mime", "fileUri": "fileURL"},
	"call":        {"name": "id", "args": "arguments", "id": "id"},
	"result":      {"name": "id", "response": "arguments", "id": "id", "willContinue": "bool", "scheduling": "=SILENT WHEN_IDLE INTERRUPT"},
	"tools":       {"functionDeclarations": "[]declaration", "googleSearch": "empty", "codeExecution": "empty"},
	"empty":       {},
	"declaration": {"name": "id", "description": "text", "parameters": "data", "parametersJsonSchema": "data", "response": "data", "responseJsonSchema": "data", "behavior": "=BLOCKING NON_BLOCKING"},
	"config":      {"functionCallingConfig": "calling"},
	"calling":     {"mode": "=AUTO ANY NONE VALIDATED MODE_UNSPECIFIED", "allowedFunctionNames": "[]id"},
	"safety":      {"category": "id", "threshold": "id"},
	"generation": {
		"temperature": "number", "topP": "number", "topK": "number", "candidateCount": "number", "maxOutputTokens": "number", "stopSequences": "[]text",
		"presencePenalty": "number", "frequencyPenalty": "number", "seed": "number", "responseLogprobs": "bool", "logprobs": "number",
		"responseMimeType": "=text/plain application/json text/x.enum", "responseSchema": "data", "responseJsonSchema": "data",
		"responseModalities": "[]=TEXT IMAGE AUDIO", "thinkingConfig": "thinkingGemini", "imageConfig": "imageGemini", "mediaResolution": "id",
	},
	"thinkingGemini": {"thinkingBudget": "number", "includeThoughts": "bool", "thinkingLevel": "=MINIMAL LOW MEDIUM HIGH"},
	"imageGemini":    {"aspectRatio": "id", "imageSize": "id"},
}

var geminiRequired = map[string][]string{
	"request": {"contents"}, "turn": {"parts"}, "call": {"name"}, "result": {"name", "response"},
	"declaration": {"name"}, "safety": {"category", "threshold"}, "blob": {"mimeType", "data"},
}

func geminiKey(field string) string {
	var b strings.Builder
	for _, c := range field {
		if c >= 'A' && c <= 'Z' {
			b.WriteByte('_')
			c += 'a' - 'A'
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (n *nativeRequest) readGemini(v gjson.Result, depth int) (any, error) {
	kind := "request"
	if v.Get("generateContentRequest").Exists() || v.Get("generate_content_request").Exists() {
		kind = "count"
	}
	return n.geminiValue(kind, v, depth)
}

func (n *nativeRequest) geminiValue(kind string, v gjson.Result, depth int) (any, error) {
	if item, ok := strings.CutPrefix(kind, "[]"); ok {
		return n.geminiArray(item, v, depth)
	}
	fields, ok := geminiShapes[kind]
	if !ok {
		return n.read(kind, v, depth)
	}
	n.nodes++
	if n.nodes > maxNativeNodes || depth > 32 {
		return nil, ErrUnsupported
	}
	raw, err := object(v)
	if err != nil {
		return nil, err
	}
	m := make(map[string]gjson.Result, len(raw))
	for key, child := range raw {
		if _, known := fields[key]; !known {
			for name := range fields {
				if geminiKey(name) == key {
					key = name
					break
				}
			}
		}
		if fields[key] == "" || m[key].Exists() {
			return nil, ErrUnsupported
		}
		m[key] = child
	}
	for _, key := range geminiRequired[kind] {
		if !m[key].Exists() {
			return nil, ErrUnsupported
		}
	}
	switch kind {
	case "part", "tools":
		if len(m) != 1 {
			return nil, ErrUnsupported
		}
		// Text is scanned after adjacent fragments have been joined.
		if kind == "part" && m["text"].Exists() {
			if m["text"].Type != gjson.String {
				return nil, ErrUnsupported
			}
			return map[string]any{"text": m["text"].Str}, nil
		}
	case "generation":
		n.x.jsonOutput = m["responseMimeType"].Str == "application/json"
	case "blob", "remoteFile":
		media := m["mimeType"].Str
		if !validMediaType(media) {
			return nil, ErrUnsupported
		}
		field := "data"
		if kind == "remoteFile" {
			field = "fileUri"
		}
		data := m[field].Str
		if (field == "data" && !attachmentBase64(data)) || (field == "fileUri" && !attachmentHTTPS(data)) {
			return nil, ErrUnsupported
		}
		file, err := n.opaqueFile(data)
		if err != nil {
			return nil, err
		}
		if n.ocr != nil && strings.HasPrefix(strings.ToLower(media), "image/") {
			if field == "fileUri" {
				return nil, ErrImageUnread
			}
			data, media, err = n.imageBase64(data, media)
			if err != nil {
				return nil, err
			}
			file = protocolLiteral(data)
		}
		result := map[string]any{"mimeType": protocolLiteral(media), field: file}
		if name := m["displayName"]; name.Exists() {
			result["displayName"], err = n.readAttachment("attachmentName", name)
		}
		return result, err
	}
	out := make(map[string]any, len(m))
	for key, child := range m {
		value, err := n.geminiValue(fields[key], child, depth+1)
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, nil
}

func (n *nativeRequest) geminiArray(item string, v gjson.Result, depth int) (any, error) {
	if !v.IsArray() {
		return nil, ErrUnsupported
	}
	out := make([]any, 0)
	var err error
	// Adjacent text parts can split a credential or a personal identifier.
	var text strings.Builder
	flush := func() bool {
		if text.Len() == 0 {
			return true
		}
		var s string
		s, err = n.scan(text.String())
		text.Reset()
		out = append(out, map[string]any{"text": s})
		return err == nil
	}
	v.ForEach(func(_, child gjson.Result) bool {
		value, e := n.geminiValue(item, child, depth+1)
		if e != nil {
			err = e
			return false
		}
		if item == "part" {
			if s, ok := value.(map[string]any)["text"].(string); ok {
				if len(s) > MaxChatBytes-text.Len() {
					err = ErrUnsupported
					return false
				}
				text.WriteString(s)
				return true
			}
			if !flush() {
				return false
			}
		}
		out = append(out, value)
		return true
	})
	if err != nil || !flush() {
		return nil, err
	}
	if len(out) == 0 && (item == "turn" || item == "part" || item == "declaration") {
		return nil, ErrUnsupported
	}
	return out, nil
}
