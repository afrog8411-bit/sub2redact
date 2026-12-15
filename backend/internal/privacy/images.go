package privacy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

var imageModel = regexp.MustCompile(`^gpt-image-[1-9]([.][0-9]{1,2})?(-(mini|flare|sunburst))?(-[0-9]{4}-[0-9]{2}-[0-9]{2})?$`)
var imageSize = regexp.MustCompile(`^[1-9][0-9]{1,3}x[1-9][0-9]{1,3}$`)
var imageChoices = map[string][]string{
	"quality":         {"low", "medium", "high", "auto", "standard", "hd"},
	"complexity":      {"low", "medium", "high", "auto"},
	"background":      {"auto", "opaque", "transparent"},
	"output_format":   {"png", "jpeg", "webp"},
	"response_format": {"b64_json", "url"},
	"moderation":      {"auto", "low"},
	"input_fidelity":  {"high", "low"},
	"style":           {"natural", "vivid"},
}

type imagePart struct {
	name, filename, mime string
	data                 []byte
}

type imageEnvelope struct {
	fields map[string]any
	parts  []imagePart
	count  int
}

// PrepareImageContext rebuilds the entire wire envelope. Never reuse the
// incoming Content-Type (including its boundary) or the client's part headers.
func (e *Engine) PrepareImageContext(ctx context.Context, body []byte, contentType, protocol string, userID, keyID int64, mode string, version int64) ([]byte, string, *Exchange, error) {
	if len(body) > MaxMediaBytes || (protocol != "image_generation" && protocol != "image_edit") {
		return nil, "", nil, ErrUnsupported
	}
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, "", nil, ErrUnsupported
	}
	r := imageEnvelope{fields: make(map[string]any)}
	edit := protocol == "image_edit"
	switch media {
	case "application/json":
		err = r.readJSON(ctx, body, edit)
	case "multipart/form-data":
		err = r.readForm(ctx, body, params["boundary"], edit)
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return nil, "", nil, err
	}
	prompt, _ := r.fields["prompt"].(string)
	if strings.TrimSpace(prompt) == "" || (edit && r.count == 0) {
		return nil, "", nil, ErrUnsupported
	}
	p, err := e.newScanner(ctx, protocol, len(prompt), userID, keyID, mode, version)
	if err != nil {
		return nil, "", nil, err
	}
	success := false
	defer func() {
		if !success {
			p.x.Close()
		}
	}()
	if _, err = p.scan(prompt); err != nil {
		return nil, "", nil, err
	}
	if err = r.checkImages(p); err != nil {
		return nil, "", nil, err
	}
	replace := p.replacer()
	if model, ok := r.fields["model"].(string); ok {
		if _, err = replace.mask(model, true); err != nil {
			return nil, "", nil, ErrBlocked
		}
	}
	r.fields["prompt"], err = replace.mask(prompt, false)
	if err != nil {
		return nil, "", nil, err
	}
	p.x.values = replace.used
	clean, ct, err := r.encode(media)
	if ctx.Err() != nil {
		return nil, "", nil, ErrUnavailable
	}
	if err != nil || len(clean) > MaxMediaBytes {
		return nil, "", nil, ErrUnsupported
	}
	p.x.Body = clean
	success = true
	return clean, ct, p.x, nil
}

func (r *imageEnvelope) field(name string, v gjson.Result, form bool) error {
	if _, ok := r.fields[name]; ok {
		return ErrUnsupported
	}
	s := v.String()
	if len(s) > MaxChatBytes || !utf8.ValidString(s) {
		return ErrUnsupported
	}
	switch name {
	case "n", "output_compression", "partial_images":
		if !form && v.Type != gjson.Number {
			return ErrUnsupported
		}
		n, err := strconv.Atoi(v.Raw)
		if err != nil || n < 0 || n > 100 || (name == "n" && (n < 1 || n > 10)) || (name == "partial_images" && n > 3) {
			return ErrUnsupported
		}
		r.fields[name] = n
	case "stream":
		if !form && v.Type != gjson.True && v.Type != gjson.False || s != "true" && s != "false" {
			return ErrUnsupported
		}
		r.fields[name] = s == "true"
	default:
		if v.Type != gjson.String {
			return ErrUnsupported
		}
		switch name {
		case "prompt": // Scanned once with the scoped policy below.
		case "user":
			if hasCredentialLiteral(s) {
				return ErrBlocked
			}
		case "model":
			if !imageModel.MatchString(s) {
				return ErrUnsupported
			}
		case "size":
			if s != "auto" && !imageSize.MatchString(s) {
				return ErrUnsupported
			}
		default:
			if !slices.Contains(imageChoices[name], s) {
				return ErrUnsupported
			}
		}
		r.fields[name] = s
	}
	return nil
}

func (r *imageEnvelope) recordPart(ctx context.Context, name string) error {
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	if name == "image" || name == "image[]" {
		r.count++
		if r.count > 16 {
			return ErrUnsupported
		}
	} else {
		for _, part := range r.parts {
			if part.name == name {
				return ErrUnsupported
			}
		}
	}
	return nil
}

func (r *imageEnvelope) inline(ctx context.Context, name string, v gjson.Result) error {
	if v.IsObject() {
		obj, err := object(v)
		if err != nil || len(obj) != 1 {
			return ErrUnsupported
		}
		v = obj["image_url"]
		if !v.Exists() {
			v = obj["url"]
		}
	}
	if v.Type != gjson.String {
		return ErrUnsupported
	}
	if strings.HasPrefix(v.Str, "data:") {
		prefix, payload, ok := strings.Cut(v.Str, ",")
		if !ok || !slices.Contains([]string{"data:image/png;base64", "data:image/jpeg;base64", "data:image/webp;base64"}, prefix) {
			return ErrUnsupported
		}
		if base64.RawStdEncoding.DecodedLen(len(strings.TrimRight(payload, "="))) > MaxImageBytes || !attachmentBase64(payload) {
			return ErrUnsupported
		}
	} else if !attachmentHTTPS(v.Str) {
		return ErrUnsupported
	}
	return r.recordPart(ctx, name)
}

func (r *imageEnvelope) readJSON(ctx context.Context, body []byte, edit bool) error {
	if !utf8.Valid(body) || !gjson.ValidBytes(body) {
		return ErrUnsupported
	}
	obj, err := object(gjson.ParseBytes(body))
	if err != nil {
		return err
	}
	for name, v := range obj {
		switch name {
		case "image", "images":
			if !edit || r.count != 0 {
				return ErrUnsupported
			}
			if v.IsArray() {
				v.ForEach(func(_, item gjson.Result) bool {
					err = r.inline(ctx, "image", item)
					return err == nil
				})
				if err == nil && r.count == 0 {
					return ErrUnsupported
				}
			} else if name == "image" {
				err = r.inline(ctx, name, v)
			} else {
				return ErrUnsupported
			}
		case "mask", "markup":
			if !edit {
				return ErrUnsupported
			}
			err = r.inline(ctx, name, v)
		default:
			if err := r.field(name, v, false); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		r.fields[name] = json.RawMessage(v.Raw)
	}
	return nil
}

func (r *imageEnvelope) readForm(ctx context.Context, body []byte, boundary string, edit bool) error {
	if boundary == "" || len(boundary) > 70 {
		return ErrUnsupported
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return nil
		}
		if err != nil || part.Header.Get("Content-Transfer-Encoding") != "" {
			return ErrUnsupported
		}
		name := part.FormName()
		file := name == "image" || name == "image[]" || name == "mask" || name == "markup"
		limit := MaxChatBytes
		if file {
			if !edit {
				return ErrUnsupported
			}
			limit = MaxImageBytes
		} else if part.FileName() != "" {
			return ErrUnsupported
		}
		data, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
		if err != nil || len(data) > limit {
			return ErrUnsupported
		}
		if file {
			filename, typ := part.FileName(), part.Header.Get("Content-Type")
			if len(data) == 0 || strings.ContainsAny(filename, "\r\n\x00") {
				return ErrUnsupported
			}
			if typ != "" {
				if _, _, err := mime.ParseMediaType(typ); err != nil {
					return ErrUnsupported
				}
			}
			if hasCredentialLiteral(filename) || hasCredentialLiteral(typ) {
				return ErrBlocked
			}
			if err := r.recordPart(ctx, name); err != nil {
				return err
			}
			r.parts = append(r.parts, imagePart{name, filename, typ, data})
		} else {
			s := string(data)
			err = r.field(name, gjson.Result{Type: gjson.String, Str: s, Raw: s}, true)
		}
		if err != nil {
			return err
		}
	}
}

func (r *imageEnvelope) encode(media string) ([]byte, string, error) {
	delete(r.fields, "user")
	if media == "application/json" {
		body, err := json.Marshal(r.fields)
		return body, media, err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, value := range r.fields {
		if err := w.WriteField(name, fmt.Sprint(value)); err != nil {
			return nil, "", err
		}
	}
	for _, part := range r.parts {
		header := make(textproto.MIMEHeader)
		if part.mime != "" {
			header.Set("Content-Type", part.mime)
		}
		disposition := mime.FormatMediaType("form-data", map[string]string{"name": part.name})
		if part.filename != "" {
			disposition = multipart.FileContentDisposition(part.name, part.filename)
		}
		header.Set("Content-Disposition", disposition)
		dst, err := w.CreatePart(header)
		if err != nil {
			return nil, "", err
		}
		if _, err = dst.Write(part.data); err != nil {
			return nil, "", err
		}
	}
	err := w.Close()
	return buf.Bytes(), w.FormDataContentType(), err
}
