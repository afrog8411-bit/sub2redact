package privacy

import (
	"encoding/base64"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const maxTextAttachmentBytes = 256 << 10

func (n *nativeRequest) addAttachment(size int) error {
	if size <= 0 || n.attachments >= 16 || size > MaxMediaBytes-n.attachmentBytes {
		return ErrUnsupported
	}
	n.attachments++
	n.attachmentBytes += size
	return nil
}

// Keep the original text-only path and its block and field limits.
func attachmentList(kind string, v gjson.Result) string {
	var item string
	switch kind {
	case "chatMessage":
		item = "userChat"
	case "responseMessage":
		item = "userResponses"
	case "message":
		item = "userMessages"
	default:
		return ""
	}
	found := false
	v.ForEach(func(_, child gjson.Result) bool {
		found = attachmentKind(item, child.Get("type").Str) != ""
		return !found
	})
	if found {
		return item
	}
	return ""
}

func attachmentKind(item, typ string) string {
	switch item {
	case "userChat":
		if typ == "image_url" {
			return "chatImage"
		}
		if typ == "file" {
			return "chatFile"
		}
	case "userResponses":
		if typ == "input_image" {
			return "responseImage"
		}
		if typ == "input_file" {
			return "responseFile"
		}
	case "userMessages":
		if typ == "image" {
			return "messageImage"
		}
		if typ == "document" {
			return "messageDocument"
		}
	}
	return ""
}

func decodeAttachment(s string, limit int) ([]byte, error) {
	if len(s) > base64.StdEncoding.EncodedLen(limit) || strings.ContainsAny(s, "\r\n") {
		return nil, ErrUnsupported
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(b) == 0 || len(b) > limit {
		return nil, ErrUnsupported
	}
	return b, nil
}

func sanitizedImageMIME(mime string) string {
	if mime == "image/webp" {
		return "image/png"
	}
	return mime
}

// Only the file structure and metadata are sanitized. Pixels remain visible.
func (n *nativeRequest) inlineImage(mime, s string) (protocolLiteral, error) {
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/webp" {
		return "", ErrUnsupported
	}
	if err := n.addAttachment(len(s)); err != nil {
		return "", err
	}
	b, err := decodeAttachment(s, MaxImageBytes)
	if err != nil {
		return "", err
	}
	if http.DetectContentType(b) != mime {
		return "", ErrUnsupported
	}
	clean, actual, err := SanitizeImage(b)
	if err != nil {
		return "", err
	}
	n.imageOutputBytes += base64.StdEncoding.EncodedLen(len(clean))
	if actual != sanitizedImageMIME(mime) || n.imageOutputBytes > MaxMediaBytes {
		return "", ErrUnsupported
	}
	return protocolLiteral(base64.StdEncoding.EncodeToString(clean)), nil
}

type encodedTextAttachment struct{ prefix, text string }

func (a encodedTextAttachment) mask(r *nativeMatcher) (string, error) {
	masked, err := r.mask(a.text, false)
	if err != nil {
		return "", err
	}
	return a.prefix + base64.StdEncoding.EncodeToString([]byte(masked)), nil
}

func (n *nativeRequest) attachmentText(s string) (string, error) {
	if len(s) == 0 || len(s) > maxTextAttachmentBytes || !utf8.ValidString(s) || strings.IndexFunc(s, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\r' && c != '\t' }) >= 0 {
		return "", ErrUnsupported
	}
	return n.scan(s)
}
func (n *nativeRequest) inlineText(s string) (encodedTextAttachment, error) {
	if err := n.addAttachment(len(s)); err != nil {
		return encodedTextAttachment{}, err
	}
	b, err := decodeAttachment(s, maxTextAttachmentBytes)
	if err != nil {
		return encodedTextAttachment{}, err
	}
	text, err := n.attachmentText(string(b))
	return encodedTextAttachment{text: text}, err
}

func (n *nativeRequest) readAttachment(kind string, v gjson.Result) (any, error) {
	switch kind {
	case "attachmentName":
		if len(v.Str) <= 4 || len(v.Str) > 255 || strings.ContainsAny(v.Str, "/\\:") || !strings.HasSuffix(strings.ToLower(v.Str), ".txt") {
			return nil, ErrUnsupported
		}
		return n.attachmentText(v.Str)
	case "imageDataURL":
		header, data, ok := strings.Cut(v.Str, ";base64,")
		mime, valid := strings.CutPrefix(header, "data:")
		if !ok || !valid {
			return nil, ErrUnsupported
		}
		clean, err := n.inlineImage(mime, data)
		if err != nil {
			return nil, err
		}
		return protocolLiteral("data:"+sanitizedImageMIME(mime)+";base64,") + clean, nil
	case "textDataURL":
		const prefix = "data:text/plain;base64,"
		data, hasPrefix := strings.CutPrefix(v.Str, prefix)
		a, err := n.inlineText(data)
		if hasPrefix {
			a.prefix = prefix
		}
		return a, err
	}
	m, err := object(v)
	if err != nil || len(m) != 3 || m["data"].Type != gjson.String {
		return nil, ErrUnsupported
	}
	n.nodes += 3
	if n.nodes > maxNativeNodes {
		return nil, ErrUnsupported
	}
	typ, mime, data := m["type"].Str, m["media_type"].Str, m["data"].Str
	var cleaned any
	switch {
	case kind == "imageSource" && typ == "base64":
		cleaned, err = n.inlineImage(mime, data)
		mime = sanitizedImageMIME(mime)
	case kind == "documentSource" && mime == "text/plain" && typ == "text":
		if err = n.addAttachment(len(data)); err == nil {
			cleaned, err = n.attachmentText(data)
		}
	default:
		return nil, ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"type": protocolLiteral(typ), "media_type": protocolLiteral(mime), "data": cleaned}, nil
}
