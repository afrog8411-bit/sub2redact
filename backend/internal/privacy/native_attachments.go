package privacy

import (
	"encoding/base64"
	"mime"
	"net"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"
)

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

// Attachments are opaque to the text scanner. Validate only the envelope,
// never fetch references, and preserve all bytes including embedded metadata.
func attachmentHTTPS(s string) bool {
	if len(s) > 16384 || strings.ContainsAny(s, "\\\r\n\x00") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.Contains(host, "%") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	return strings.Contains(host, ".")
}

func attachmentBase64(s string) bool {
	if len(s) == 0 || len(s)%4 != 0 {
		return false
	}
	// Check padding and alphabet without allocating a decoded file.
	for i := 0; i < len(s)-4; i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/') {
			return false
		}
	}
	tail := s[len(s)-4:]
	if strings.ContainsAny(tail, "\r\n") {
		return false
	}
	_, err := base64.StdEncoding.Strict().DecodeString(tail)
	return err == nil
}

func validMediaType(s string) bool {
	t, _, err := mime.ParseMediaType(s)
	return err == nil && strings.Contains(t, "/") && len(s) <= 256 && !strings.ContainsAny(s, "\r\n")
}
func (n *nativeRequest) opaqueFile(s string) (protocolLiteral, error) {
	if err := n.addAttachment(len(s)); err != nil {
		return "", err
	}
	return protocolLiteral(s), nil
}

func (n *nativeRequest) readAttachment(kind string, v gjson.Result) (any, error) {
	s := v.Str
	switch kind {
	case "attachmentName":
		if s == "" || len(s) > 255 || strings.ContainsAny(s, "\r\n\x00") {
			return nil, ErrUnsupported
		}
		return protocolLiteral(s), nil
	case "fileURL":
		if !attachmentHTTPS(s) {
			return nil, ErrUnsupported
		}
		return n.opaqueFile(s)
	case "imageDataURL", "fileData":
		if kind == "imageDataURL" && n.ocr != nil {
			if err := n.addAttachment(len(s)); err != nil {
				return nil, err
			}
			checked, err := n.imageURL(s)
			return protocolLiteral(checked), err
		}
		if kind == "imageDataURL" && attachmentHTTPS(s) {
			return n.opaqueFile(s)
		}
		data := s
		if strings.HasPrefix(s, "data:") {
			media, payload, ok := strings.Cut(s[5:], ";base64,")
			if !ok || !validMediaType(media) || (kind == "imageDataURL" && !strings.HasPrefix(media, "image/")) {
				return nil, ErrUnsupported
			}
			data = payload
		} else if kind == "imageDataURL" {
			return nil, ErrUnsupported
		}
		if !attachmentBase64(data) {
			return nil, ErrUnsupported
		}
		return n.opaqueFile(s)
	}
	m, err := object(v)
	if err != nil {
		return nil, err
	}
	if len(m) == 2 && m["type"].Str == "url" && attachmentHTTPS(m["url"].Str) {
		if kind == "imageSource" && n.ocr != nil {
			return nil, ErrImageUnread
		}
		ref, err := n.opaqueFile(m["url"].Str)
		return map[string]any{"type": protocolLiteral("url"), "url": ref}, err
	}
	typ, media, data := m["type"].Str, m["media_type"].Str, m["data"].Str
	if len(m) != 3 || !validMediaType(media) || (kind == "imageSource" && !strings.HasPrefix(media, "image/")) {
		return nil, ErrUnsupported
	}
	if !(typ == "base64" && attachmentBase64(data) || kind == "documentSource" && typ == "text" && media == "text/plain") {
		return nil, ErrUnsupported
	}
	if kind == "imageSource" && n.ocr != nil {
		if err = n.addAttachment(len(data)); err != nil {
			return nil, err
		}
		data, media, err = n.imageBase64(data, media)
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": protocolLiteral(typ), "media_type": protocolLiteral(media), "data": protocolLiteral(data)}, nil
	}
	file, err := n.opaqueFile(data)
	return map[string]any{"type": protocolLiteral(typ), "media_type": protocolLiteral(media), "data": file}, err
}
