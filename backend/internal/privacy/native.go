package privacy

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/tidwall/gjson"
)

// Native envelopes are closed schemas. Only tool arguments and JSON schemas
// admit arbitrary keys. Those are still scanned, including keys and numbers.
type nativeFields map[string]string

var nativeShapes = map[string]nativeFields{
	"input_tokens":      inputTokensFields,
	"chatImage":         {"type": "=image_url", "image_url": "imageURL"},
	"imageURL":          {"url": "imageDataURL", "detail": "=auto low high"},
	"chatFile":          {"type": "=file", "file": "fileContent"},
	"fileContent":       {"filename": "attachmentName", "file_data": "fileData"},
	"responseImage":     {"type": "=input_image", "image_url": "imageDataURL", "detail": "=auto low high original"},
	"responseFile":      {"type": "=input_file", "filename": "attachmentName", "file_data": "fileData", "file_url": "fileURL"},
	"messageImage":      {"type": "=image", "source": "imageSource", "cache_control": "cache"},
	"messageDocument":   {"type": "=document", "source": "documentSource", "cache_control": "cache", "title": "text", "context": "text"},
	"namespace":         {"type": "=namespace", "name": "id", "description": "text", "tools": "[]function"},
	"contextManagement": {"edits": "[]clearThinking"},
	"clearThinking":     {"type": "=clear_thinking_20251015", "keep": "=all"},
	"chat": {
		"model": "id", "messages": "[]chatMessage", "tools": "[]chatTool", "tool_choice": "chatChoice", "parallel_tool_calls": "bool",
		"stream": "bool", "stream_options": "streamOptions", "store": "false", "temperature": "number", "top_p": "number", "n": "number",
		"max_tokens": "number", "max_completion_tokens": "number", "frequency_penalty": "number", "presence_penalty": "number", "seed": "number",
		"stop": "stop", "reasoning_effort": "=none minimal low medium high xhigh", "response_format": "chatFormat", "service_tier": "=auto default priority flex",
		"user": "dropString", "prompt_cache_key": "cacheKey",
	},
	"chatMessage":    {"role": "=user assistant developer system", "name": "id", "content": "chatText"},
	"chatAssistant":  {"role": "=assistant", "name": "id", "content": "chatText", "tool_calls": "[]chatCall"},
	"chatResult":     {"role": "=tool", "tool_call_id": "id", "content": "chatText"},
	"chatTool":       {"type": "=function", "function": "chatFunction"},
	"chatFunction":   {"name": "id", "description": "text", "parameters": "data", "strict": "bool"},
	"chatCall":       {"id": "id", "type": "=function", "function": "chatInvocation"},
	"chatInvocation": {"name": "id", "arguments": "args"},
	"chatChoice":     {"type": "=function", "function": "chatName"},
	"chatName":       {"name": "id"},
	"streamOptions":  {"include_usage": "bool", "include_obfuscation": "bool"},
	"outputConfig":   {"effort": "=low medium high xhigh max"},
	"responses": {"model": "id", "input": "input", "instructions": "text", "tools": "[]responseTool", "tool_choice": "choice", "stream": "bool", "store": "false", "parallel_tool_calls": "bool", "temperature": "number", "top_p": "number", "max_output_tokens": "number", "reasoning": "reasoning", "text": "settings", "service_tier": "=auto default priority flex", "truncation": "=auto disabled",
		"include": "[]=reasoning.encrypted_content", "prompt_cache_key": "cacheKey", "client_metadata": "dropClient", "user": "dropString"},
	"messages":             {"model": "id", "messages": "[]message", "system": "system", "tools": "[]tool", "tool_choice": "toolChoice", "stream": "bool", "temperature": "number", "top_p": "number", "top_k": "number", "max_tokens": "number", "stop_sequences": "[]text", "metadata": "dropClaude", "output_config": "outputConfig", "thinking": "thinking", "context_management": "contextManagement", "cache_control": "cache"},
	"count_tokens":         {"model": "id", "messages": "[]message", "system": "system", "tools": "[]tool", "tool_choice": "toolChoice", "metadata": "dropClaude", "output_config": "outputConfig", "thinking": "thinking", "context_management": "contextManagement", "cache_control": "cache"},
	"reasoning":            {"effort": "=none minimal low medium high xhigh", "summary": "=auto concise detailed"},
	"settings":             {"verbosity": "=low medium high", "format": "responseFormat"},
	"format":               {"type": "=text json_object"},
	"chatFormat":           {"type": "=json_schema", "json_schema": "chatDefinition"},
	"chatDefinition":       {"name": "schemaName", "description": "text", "strict": "bool", "schema": "schemaRoot"},
	"responseFormat":       {"type": "=json_schema", "name": "schemaName", "description": "text", "strict": "bool", "schema": "schemaRoot"},
	"thinking":             {"type": "=enabled disabled adaptive", "budget_tokens": "number", "display": "=omitted summarized"},
	"cache":                {"type": "=ephemeral", "ttl": "=5m 1h"},
	"function":             {"type": "=function", "name": "id", "description": "text", "parameters": "data", "strict": "bool"},
	"tool":                 {"name": "id", "description": "text", "input_schema": "data", "strict": "bool", "cache_control": "cache"},
	"toolChoice":           {"type": "=auto any tool none", "name": "id", "disable_parallel_tool_use": "bool"},
	"functionChoice":       {"type": "=function", "name": "id"},
	"responseMessage":      {"id": "dropString", "type": "=message", "role": "=user assistant developer system", "content": "openText", "phase": "=commentary final_answer"},
	"function_call":        {"id": "dropString", "type": "=function_call", "call_id": "id", "name": "id", "arguments": "args", "status": "=completed"},
	"function_call_output": {"id": "dropString", "type": "=function_call_output", "call_id": "id", "output": "openText", "status": "=completed"},
	"message":              {"role": "=user assistant", "content": "content"},
	"tool_use":             {"type": "=tool_use", "id": "id", "name": "id", "input": "arguments", "cache_control": "cache"},
	"tool_result":          {"type": "=tool_result", "tool_use_id": "id", "content": "system", "is_error": "bool", "cache_control": "cache"},
	"openBlock":            {"type": "=input_text output_text", "text": "text"},
	"block":                {"type": "=text", "text": "text", "cache_control": "cache"},
}

var nativeRequired = map[string][]string{
	"input_tokens": {"model", "input"},
	"chatImage":    {"type", "image_url"}, "imageURL": {"url"}, "chatFile": {"type", "file"}, "fileContent": {"filename", "file_data"},
	"responseImage": {"type", "image_url"}, "responseFile": {"type"},
	"messageImage": {"type", "source"}, "messageDocument": {"type", "source"},
	"namespace": {"type", "name", "tools"}, "contextManagement": {"edits"}, "clearThinking": {"type", "keep"},
	"chat": {"model", "messages"}, "chatMessage": {"role", "content"}, "chatAssistant": {"role", "tool_calls"}, "chatResult": {"role", "tool_call_id", "content"},
	"chatTool": {"type", "function"}, "chatFunction": {"name"}, "chatCall": {"id", "type", "function"}, "chatInvocation": {"name", "arguments"},
	"chatChoice": {"type", "function"}, "chatName": {"name"},
	"responses": {"model", "input"}, "messages": {"model", "messages", "max_tokens"}, "count_tokens": {"model", "messages"},
	"function": {"type", "name"}, "tool": {"name", "input_schema"}, "functionChoice": {"type", "name"},
	"toolChoice": {"type"}, "format": {"type"}, "thinking": {"type"}, "cache": {"type"},
	"chatFormat": {"type", "json_schema"}, "chatDefinition": {"name", "schema"}, "responseFormat": {"type", "name", "schema"},
	"responseMessage": {"role", "content"}, "message": {"role", "content"},
	"function_call": {"call_id", "name", "arguments"}, "function_call_output": {"call_id", "output"},
	"tool_use": {"id", "name", "input"}, "tool_result": {"tool_use_id", "content"},
	"openBlock": {"type", "text"}, "block": {"type", "text"},
}

type nativeRequest struct {
	*scanner
	nodes           int
	attachments     int
	attachmentBytes int
	fixed           []string
	arguments       bool
	replay          []string
	schema          *schemaLimits
}

// The larger envelope budget only applies to validated attachments. Reject a
// single oversized field before passing it to the text detectors.
func (n *nativeRequest) scan(s string) (string, error) {
	if len(s) > MaxChatBytes {
		return "", ErrUnsupported
	}
	return n.scanner.scan(s)
}

type nativeArgs map[string]any

// A distinct string type prevents another replacement within a verified tag.
type preservedMarker string
type protocolLiteral string

// ProtocolFamily keeps counts in the matching generation policy, statistics and
// marker scope. The input schema remains specific to each endpoint.
func ProtocolFamily(protocol string) string {
	if protocol == "image_generation" || protocol == "image_edit" {
		return "images"
	}
	if protocol == "input_tokens" {
		return "responses"
	}
	if protocol == "count_tokens" {
		return "messages"
	}
	return protocol
}

func (p *scanner) native(protocol string, body []byte) error {
	switch protocol {
	case "gemini", "chat", "responses", "messages", "count_tokens", "input_tokens":
	default:
		return ErrUnsupported
	}
	if len(body) > MaxMediaBytes || !utf8.Valid(body) || !gjson.ValidBytes(body) {
		return ErrUnsupported
	}
	n := nativeRequest{scanner: p}
	root, err := n.read(protocol, gjson.ParseBytes(body), 0)
	if err != nil {
		return err
	}
	if len(body)-n.attachmentBytes > MaxChatBytes {
		return ErrUnsupported
	}
	replace := p.replacer()
	// Identifiers, schema keys and numeric values must retain their exact
	// semantics. Reject if a later text field identified one as sensitive.
	for _, s := range n.fixed {
		if _, err := replace.mask(s, true); err != nil {
			return ErrBlocked
		}
	}
	for _, token := range n.replay {
		if strings.HasPrefix(token, "[[SR:") {
			replace.legacy = p.legacyCandidates()
			break
		}
	}
	result, err := maskNative(root, replace)
	if err != nil {
		return err
	}
	p.x.values = replace.used
	// Accept only markers in a historical tool argument that were independently
	// reconstructed from sensitive text in this same scoped request. No lookup
	// against earlier exchanges is performed, even for the same account.
	for _, token := range n.replay {
		if current, legacy := replace.legacy[token]; legacy {
			if _, ok := p.x.values[current]; !ok {
				return ErrLegacyToolHistory
			}
			continue
		}
		if _, ok := p.x.values[token]; !ok {
			return ErrUnsupported
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > MaxMediaBytes || (n.attachments == 0 && len(encoded) > MaxChatBytes) {
		return ErrUnsupported
	}
	p.x.Body = encoded
	return nil
}

const maxNativeNodes = 16384

func (n *nativeRequest) read(kind string, v gjson.Result, depth int) (any, error) {
	if kind == "arguments" {
		n.arguments = true
		defer func() { n.arguments = false }()
		kind = "data"
	}
	n.nodes++
	if depth > 32 || n.nodes > maxNativeNodes {
		return nil, ErrUnsupported
	}
	if strings.HasPrefix(kind, "=") {
		if !slices.Contains(strings.Fields(kind[1:]), v.Str) {
			return nil, ErrUnsupported
		}
		return protocolLiteral(v.Str), nil
	}
	if item, ok := strings.CutPrefix(kind, "[]"); ok {
		return n.array(item, v, depth)
	}
	if strings.HasPrefix(kind, "schema") {
		return n.readSchema(kind, v, depth)
	}
	switch kind {
	case "imageDataURL", "fileData", "fileURL", "imageSource", "documentSource", "attachmentName":
		return n.readAttachment(kind, v)
	case "gemini":
		return n.readGemini(v, depth)
	case "id":
		if !modelID.MatchString(v.Str) {
			return nil, ErrUnsupported
		}
		n.fixed = append(n.fixed, v.Str)
		return n.scan(v.Str)
	case "number":
		if v.Type != gjson.Number {
			return nil, ErrUnsupported
		}
		n.fixed = append(n.fixed, v.Raw)
		if _, err := n.scan(v.Raw); err != nil {
			return nil, err
		}
		return json.Number(v.Raw), nil
	case "bool", "false":
		if v.Type != gjson.False && (kind == "false" || v.Type != gjson.True) {
			return nil, ErrUnsupported
		}
		return v.Bool(), nil
	case "chatText":
		if v.Type == gjson.String {
			return n.scan(v.Str)
		}
		return n.chatBlocks(v)
	case "stop":
		if v.Type == gjson.String {
			return n.scan(v.Str)
		}
		return n.array("text", v, depth)
	case "choice", "chatChoice":
		if v.IsObject() {
			if kind == "choice" {
				kind = "functionChoice"
			}
		} else {
			return n.read("=auto none required", v, depth+1)
		}
	case "text", "input", "openText", "system", "content":
		if v.Type == gjson.String {
			return n.scan(v.Str)
		}
		switch kind {
		case "input":
			return n.array("item", v, depth)
		case "openText":
			return n.array("openBlock", v, depth)
		case "system":
			return n.array("block", v, depth)
		case "content":
			return n.array("part", v, depth)
		}
		return nil, ErrUnsupported
	case "args":
		if v.Type != gjson.String || !gjson.Valid(v.Str) {
			return nil, ErrUnsupported
		}
		obj, err := n.read("arguments", gjson.Parse(v.Str), depth+1)
		if err != nil {
			return nil, err
		}
		return nativeArgs(obj.(map[string]any)), nil
	case "value":
		switch v.Type {
		case gjson.String:
			if n.arguments && v.Str != "" && (markerLen(v.Str) == len(v.Str) || legacyToolTag.MatchString(v.Str)) {
				n.replay = append(n.replay, v.Str)
				return preservedMarker(v.Str), nil
			}
			return n.scan(v.Str)
		case gjson.Number:
			return n.read("number", v, depth+1)
		case gjson.True, gjson.False:
			return v.Bool(), nil
		case gjson.Null:
			return nil, nil
		}
		if v.IsArray() {
			return n.array("value", v, depth)
		}
		kind = "data"
	}
	m, err := object(v)
	if err != nil {
		return nil, err
	}
	typ := m["type"].Str
	switch kind {
	case "userChat", "userResponses", "userMessages":
		if attachment := attachmentKind(kind, typ); attachment != "" {
			return n.read(attachment, v, depth+1)
		}
		switch kind {
		case "userChat":
			if typ != "text" || len(m) != 2 {
				return nil, ErrUnsupported
			}
			kind = "block"
		case "userResponses":
			kind = "openBlock"
		case "userMessages":
			if typ == "text" {
				kind = "block"
			} else if typ == "tool_use" || typ == "tool_result" {
				kind = typ
			} else {
				return nil, ErrUnsupported
			}
		}
	case "chatFormat", "responseFormat":
		n.x.jsonOutput = typ == "json_schema" || typ == "json_object"
		if typ != "json_schema" {
			kind = "format"
		}
	case "responseTool":
		if typ == "namespace" {
			kind = "namespace"
		} else {
			kind = "function"
		}
	case "chatMessage":
		switch m["role"].Str {
		case "tool":
			kind = "chatResult"
		case "assistant":
			if m["tool_calls"].Exists() {
				kind = "chatAssistant"
			}
		}
	case "item":
		switch typ {
		case "", "message":
			kind = "responseMessage"
		case "function_call", "function_call_output":
			kind = typ
		default:
			return nil, ErrUnsupported
		}
	case "part":
		switch typ {
		case "text":
			kind = "block"
		case "tool_use", "tool_result":
			kind = typ
		default:
			return nil, ErrUnsupported
		}
	}
	if kind == "responseFile" && m["file_data"].Exists() == m["file_url"].Exists() {
		return nil, ErrUnsupported
	}
	for _, k := range nativeRequired[kind] {
		if !m[k].Exists() {
			return nil, ErrUnsupported
		}
	}
	out := make(map[string]any, len(m))
	for k, child := range m {
		field := nativeShapes[kind][k]
		if kind == "chatAssistant" && k == "content" && child.Type == gjson.Null {
			out[k] = nil
			continue
		}
		// Never forward client identifiers verbatim. Only an opaque scoped
		// prompt cache hint is useful for upstream routing.
		switch field {
		case "cacheKey":
			if child.Type != gjson.String {
				return nil, ErrUnsupported
			}
			if len(n.scope) > 0 && strings.TrimSpace(child.Str) != "" {
				out[k] = protocolLiteral(scopedPromptKey(n.scope, child.Str))
			}
			continue
		case "dropString":
			if child.Type != gjson.String {
				return nil, ErrUnsupported
			}
			continue
		case "dropClaude", "dropClient":
			metadata, e := object(child)
			if e != nil {
				return nil, e
			}
			for key, v := range metadata {
				if v.Type != gjson.String || (field == "dropClaude" && key != "user_id") {
					return nil, ErrUnsupported
				}
			}
			continue
		}
		if kind == "data" {
			// Field names are meaningful in decoded calls, but property names
			// in an input schema describe a type rather than a supplied value.
			if n.arguments && magpie.SecretName(k) && child.Type != gjson.Null && !(child.Type == gjson.String && child.Str == "") {
				return nil, ErrBlocked
			}
			if _, err := n.scan(k); err != nil {
				return nil, err
			}
			n.fixed = append(n.fixed, k)
			field = "value"
		}
		if field == "" {
			return nil, ErrUnsupported
		}
		if k == "content" && m["role"].Str == "user" && child.IsArray() {
			if item := attachmentList(kind, child); item != "" {
				value, err := n.read("[]"+item, child, depth+1)
				if err != nil {
					return nil, err
				}
				out[k] = value
				continue
			}
		}
		value, err := n.read(field, child, depth+1)
		if err != nil {
			return nil, err
		}
		out[k] = value
	}
	if kind == "responses" {
		out["store"] = false
	}
	return out, nil
}

func (n *nativeRequest) array(item string, v gjson.Result, depth int) (any, error) {
	if !v.IsArray() {
		return nil, ErrUnsupported
	}
	if item == "block" || item == "part" || item == "userChat" || item == "userMessages" {
		return n.claudeBlocks(item, v, depth)
	}
	out := make([]any, 0)
	var err error
	var last map[string]any
	var text strings.Builder
	flush := func() bool {
		if last != nil {
			last["text"], err = n.scan(text.String())
			last = nil
			text.Reset()
		}
		return err == nil
	}
	v.ForEach(func(_, child gjson.Result) bool {
		var value any
		value, err = n.read(item, child, depth+1)
		if err != nil {
			return false
		}
		if item == "openBlock" || item == "userResponses" {
			block := value.(map[string]any)
			if s, ok := block["text"].(string); ok {
				if last != nil {
					if last["type"] != block["type"] {
						err = ErrUnsupported
						return false
					}
					text.WriteString(s)
					return true
				}
				last = block
				text.WriteString(s)
			} else if !flush() {
				return false
			}
		}
		out = append(out, value)
		return true
	})
	if err != nil || !flush() {
		return nil, err
	}
	if len(out) == 0 && item != "schemaRequired" && item != "value" && item != "tool" && item != "function" && item != "responseTool" && item != "chatTool" && item != "=reasoning.encrypted_content" {
		return nil, ErrUnsupported
	}
	return out, nil
}

// Function arguments are JSON embedded in a string. Rewrite decoded fields
// before encoding the inner document so escaping cannot hide a match.
func maskNative(v any, r *nativeMatcher) (any, error) {
	switch x := v.(type) {
	case string:
		return r.mask(x, false)
	case preservedMarker:
		if strings.HasPrefix(string(x), "[[SR:") {
			current, ok := r.legacy[string(x)]
			if !ok {
				return nil, ErrLegacyToolHistory
			}
			return current, nil
		}
		return x, nil
	case chatBlocks:
		return x.mask(r)
	case claudeBlocks:
		return x.mask(r)
	case schemaProperties:
		return x.mask(r)
	case nativeArgs:
		obj, err := maskNative(map[string]any(x), r)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(obj)
		if err != nil {
			return nil, ErrUnsupported
		}
		return string(data), nil
	case map[string]any:
		for k, child := range x {
			s, err := maskNative(child, r)
			if err != nil {
				return nil, err
			}
			x[k] = s
		}
	case []any:
		for i, child := range x {
			s, err := maskNative(child, r)
			if err != nil {
				return nil, err
			}
			x[i] = s
		}
	}
	return v, nil
}

// Snapshot patterns before masking. Merged spans must not change how later
// fields are matched. Bound total prefix work even on repetitive input.
type nativeMatcher struct {
	p         *scanner
	buckets   [256][]string
	legacy    map[string]string
	used      map[string]string
	budget    int
	remaining int
}

func (p *scanner) replacer() *nativeMatcher {
	r := &nativeMatcher{p: p, used: make(map[string]string), budget: 64 << 20, remaining: MaxChatBytes}
	if p.ocr != nil {
		for tag, value := range p.ocr.used {
			r.used[tag] = value
		}
	}
	for k := range p.tokens {
		r.buckets[k[0]] = append(r.buckets[k[0]], k)
	}
	for i := range r.buckets {
		slices.SortFunc(r.buckets[i], func(a, b string) int { return len(b) - len(a) })
	}
	return r
}
func (r *nativeMatcher) mask(s string, fixed bool) (string, error) {
	return r.maskText(s, fixed, nil)
}

func (r *nativeMatcher) maskText(s string, fixed bool, onMatch func(start, end, maskedEnd int)) (string, error) {
	if len(r.p.tokens) == 0 {
		return s, nil
	}
	var out strings.Builder
	cursor := 0
	for i := 0; i < len(s); {
		end := i
		// Examine every start inside a match, including self-overlaps. A match
		// beginning exactly at end is independent and gets its own marker.
		for j := i; j == i || j < end; j++ {
			for _, k := range r.buckets[s[j]] {
				if j+len(k) <= end {
					break
				}
				r.budget -= len(k)
				if r.budget < 0 {
					return "", ErrBlocked
				}
				if strings.HasPrefix(s[j:], k) && r.p.allowedOccurrence(s, j, k) {
					if fixed {
						return "", ErrBlocked
					}
					end = j + len(k)
					if end-i > 512 {
						return "", ErrBlocked
					}
					break
				}
			}
		}
		if end == i {
			i++
			continue
		}
		value := s[i:end]
		if err := r.p.remember(value); err != nil {
			return "", err
		}
		token := r.p.tokens[value]
		r.remaining -= len(token)
		if r.remaining < 0 {
			return "", ErrUnsupported
		}
		r.used[token] = r.p.x.values[token]
		out.WriteString(s[cursor:i])
		out.WriteString(token)
		if onMatch != nil {
			onMatch(i, end, out.Len())
		}
		cursor = end
		i = end
	}
	if cursor == 0 {
		return s, nil
	}
	out.WriteString(s[cursor:])
	return out.String(), nil
}
