package privacy

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/tidwall/gjson"
)

// This subset is for output formats only. In particular, never interpret a
// property named "description" as free text, or a tool payload as a schema.
var outputSchemaKeywords = nativeFields{
	"type": "schemaType", "title": "schemaString", "description": "text",
	"properties": "schemaProperties", "required": "[]schemaRequired", "additionalProperties": "schemaFalse",
	"$defs": "schemaDefs", "definitions": "schemaDefs", "$schema": "schemaString",
	"$ref": "schemaRef", "items": "schemaNode", "anyOf": "[]schemaNode",
	"enum": "schemaEnum", "const": "schemaLiteral", "pattern": "schemaString", "format": "schemaFormat",
	"minLength": "schemaLength", "maxLength": "schemaLength", "minItems": "schemaLength", "maxItems": "schemaLength",
	"minimum": "number", "maximum": "number", "exclusiveMinimum": "number", "exclusiveMaximum": "number", "multipleOf": "number",
}

var (
	outputSchemaName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	localDefinition  = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,128}$")
)

type schemaLimits struct {
	depth, enumValues int
	refPrefix         string
	defs              map[string]gjson.Result
}

// Like identifiers, all fixed strings must also survive the final pass over
// matches found anywhere else in the request, independently of field order.
func (n *nativeRequest) schemaFixed(s string) (any, error) {
	if _, err := n.scan(s); err != nil {
		return nil, err
	}
	n.fixed = append(n.fixed, s)
	return protocolLiteral(s), nil
}

func (n *nativeRequest) readSchema(kind string, v gjson.Result, depth int) (any, error) {
	switch kind {
	case "schemaName":
		if !outputSchemaName.MatchString(v.Str) {
			return nil, ErrUnsupported
		}
	case "schemaType":
		if v.IsArray() {
			return n.array("schemaTypeName", v, depth)
		}
		fallthrough
	case "schemaTypeName":
		switch v.Str {
		case "string", "number", "integer", "boolean", "object", "array", "null":
		default:
			return nil, ErrUnsupported
		}
	case "schemaFormat":
		switch v.Str {
		case "date-time", "time", "date", "duration", "email", "hostname", "ipv4", "ipv6", "uuid":
		default:
			return nil, ErrUnsupported
		}
	case "schemaRef":
		// Never resolve references, expand recursion or allow external URIs.
		if v.Str != "#" {
			name, ok := strings.CutPrefix(v.Str, n.schema.refPrefix)
			if !ok || !localDefinition.MatchString(name) || !n.schema.defs[name].Exists() {
				return nil, ErrUnsupported
			}
		}
	case "schemaLength":
		if _, err := strconv.ParseUint(v.Raw, 10, 32); err != nil {
			return nil, ErrUnsupported
		}
		return n.read("number", v, depth+1)
	case "schemaEnum":
		items, err := n.array("schemaLiteral", v, depth)
		if err != nil {
			return nil, err
		}
		count := len(items.([]any))
		n.schema.enumValues += count
		if n.schema.enumValues > 1000 || count > 250 && len(v.Raw) > 15000 {
			return nil, ErrUnsupported
		}
		return items, nil
	case "schemaFalse":
		if v.Type != gjson.False {
			return nil, ErrUnsupported
		}
		fallthrough
	case "schemaLiteral":
		switch v.Type {
		case gjson.Number:
			return n.read("number", v, depth+1)
		case gjson.False, gjson.True, gjson.Null:
			_, err := n.schemaFixed(v.Raw)
			return v.Value(), err
		}
	case "schemaString", "schemaRequired":
	case "schemaRoot", "schemaNode", "schemaSecret", "schemaProperties", "schemaDefs":
		return n.schemaObject(kind, v, depth)
	default:
		return nil, ErrUnsupported
	}
	if v.Type != gjson.String {
		return nil, ErrUnsupported
	}
	return n.schemaFixed(v.Str)
}

func (n *nativeRequest) schemaObject(kind string, v gjson.Result, depth int) (any, error) {
	if kind == "schemaRoot" && len(v.Raw) > 120000 {
		return nil, ErrUnsupported
	}
	m, err := object(v)
	if err != nil {
		return nil, err
	}
	if kind == "schemaRoot" {
		if m["type"].Str != "object" || m["anyOf"].Exists() || m["$ref"].Exists() {
			return nil, ErrUnsupported
		}
		n.schema = &schemaLimits{}
		for _, key := range []string{"$defs", "definitions"} {
			defs, ok := m[key]
			if !ok {
				continue
			}
			if n.schema.defs != nil {
				return nil, ErrUnsupported
			}
			n.schema.refPrefix = "#/" + key + "/"
			n.schema.defs, err = object(defs)
			if err != nil {
				return nil, err
			}
		}
	}
	names := kind == "schemaProperties" || kind == "schemaDefs"
	if !names {
		n.schema.depth++
		defer func() { n.schema.depth-- }()
		if n.schema.depth > 10 || !(m["type"].Exists() || m["$ref"].Exists() || m["anyOf"].Exists() || m["enum"].Exists() || m["const"].Exists()) {
			return nil, ErrUnsupported
		}
	}
	out := make(map[string]any, len(m))
	for key, child := range m {
		field := outputSchemaKeywords[key]
		if names {
			if key == "__proto__" {
				return nil, ErrUnsupported
			}
			field = "schemaNode"
			if magpie.SecretName(key) {
				field = "schemaSecret"
			}
		} else {
			if field == "" || key == "multipleOf" && child.Num <= 0 {
				return nil, ErrUnsupported
			}
			// Zod's Draft 7 dialect declaration is a fixed identifier. No
			// custom dialects, nested base changes or other URIs are accepted.
			if (field == "schemaDefs" || key == "$schema") && kind != "schemaRoot" {
				return nil, ErrUnsupported
			}
			if key == "$schema" && child.Str != "http://json-schema.org/draft-07/schema#" {
				return nil, ErrUnsupported
			}
			// A credential field can describe a type, but cannot supply a
			// value, even indirectly through a reference or a union.
			if kind == "schemaSecret" {
				switch key {
				case "type", "title", "description", "format", "minLength", "maxLength":
				default:
					return nil, ErrBlocked
				}
			}
		}
		if _, err := n.schemaFixed(key); err != nil {
			return nil, err
		}
		out[key], err = n.read(field, child, depth+1)
		if err != nil {
			return nil, err
		}
	}
	if kind == "schemaProperties" {
		props := make(schemaProperties, 0, len(m))
		v.ForEach(func(k, _ gjson.Result) bool {
			props = append(props, schemaProperty{k.Str, out[k.Str]})
			return true
		})
		return props, nil
	}
	return out, nil
}

// Output field order follows properties, while encoding a Go map would sort
// the names. Encode only the checked, recursively masked values in input order.
type schemaProperty struct {
	name  string
	value any
}
type schemaProperties []schemaProperty

func (p schemaProperties) mask(r *nativeMatcher) (any, error) {
	buf := []byte{'{'}
	for i, prop := range p {
		value, err := maskNative(prop.value, r)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(value)
		if err != nil {
			return nil, ErrUnsupported
		}
		if i != 0 {
			buf = append(buf, ',')
		}
		key, _ := json.Marshal(prop.name)
		buf = append(buf, key...)
		buf = append(buf, ':')
		buf = append(buf, data...)
	}
	return json.RawMessage(append(buf, '}')), nil
}
