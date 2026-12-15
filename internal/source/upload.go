package source

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"slices"
	"time"
)

// rawFile is the file parameter that is the whole of the call's body, a
// body that is exactly {param} of type file: the body is then that file's
// bytes as they are, with no form around them, for a service whose upload
// takes nothing else. ok is false for every other body, a multipart one
// among them.
func (c *Call) rawFile() (p *Param, ok bool) {
	s, isString := c.Request.Body.(string)
	if !isString {
		return nil, false
	}
	m := mark.FindStringSubmatch(s)
	if m == nil || m[0] != s {
		return nil, false
	}
	p, ok = c.param(m[1])
	return p, ok && p.Type == "file"
}

// requestBody is the body of the call's request and its Content-Type, nil
// and "" for a call with none: the JSON a build command printed, sent as it
// is; else, for a body that is one file parameter alone, that file's bytes
// as an octet stream, or as application/json where the parameter says the
// file is JSON; else, for one that names a file among other values, a
// multipart upload; else the template filled, as JSON. The errors are fixed
// words: what a body holds is never said, since it may hold a secret.
func (c *Call) requestBody(built json.RawMessage, vals map[string]value, credential string) (body io.Reader, contentType string, err error) {
	file, raw := c.rawFile()
	switch {
	case built != nil:
		return bytes.NewReader(built), "application/json", nil
	case c.Request.Body == nil:
		return nil, "", nil
	case raw && file.JSON:
		return bytes.NewReader(vals[file.Name].file), "application/json", nil
	case raw:
		return bytes.NewReader(vals[file.Name].file), "application/octet-stream", nil
	case c.hasFileParam():
		form, contentType, err := c.multipart(vals, credential)
		if err != nil {
			return nil, "", errors.New("the body cannot be sent as an upload")
		}
		return bytes.NewReader(form), contentType, nil
	}
	filled, _ := fill(c.Request.Body, vals, credential)
	doc, err := json.Marshal(filled)
	if err != nil {
		return nil, "", errors.New("the body cannot be sent as JSON")
	}
	return bytes.NewReader(doc), "application/json", nil
}

// bound is how long the call's request may take, from the connection to the
// last byte of the answer: UploadTimeout where its body carries a file, raw
// or in a multipart upload, since the service reads the whole file before it
// answers, and Timeout for every other call. A body a build command printed
// is JSON, whatever the template says, so it never carries one.
func (c *Call) bound(built json.RawMessage) time.Duration {
	if built == nil && c.hasFileParam() {
		return UploadTimeout
	}
	return Timeout
}

// hasFileParam reports whether the body's template names a file parameter.
// Such a body is sent as an upload, not as JSON: the file's own bytes where
// it is that parameter alone (rawFile), a multipart form otherwise; what
// names none is sent as it always was.
func (c *Call) hasFileParam() bool {
	var walk func(v any) bool
	walk = func(v any) bool {
		switch v := v.(type) {
		case map[string]any:
			for _, child := range v {
				if walk(child) {
					return true
				}
			}
		case []any:
			for _, child := range v {
				if walk(child) {
					return true
				}
			}
		case string:
			for _, m := range mark.FindAllStringSubmatch(v, -1) {
				if p, ok := c.param(m[1]); ok && p.Type == "file" {
					return true
				}
			}
		}
		return false
	}
	return walk(c.Request.Body)
}

// multipart is the body's template filled as a multipart upload: each file
// parameter one file part under the body's key for it, every other value a
// text field. Keys go in order, as JSON's do. A whole value whose optional
// parameter was not given is left out, as fill leaves it.
func (c *Call) multipart(vals map[string]value, credential string) (raw []byte, contentType string, err error) {
	top, _ := c.Request.Body.(map[string]any)
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, k := range keys {
		if s, ok := top[k].(string); ok {
			if m := mark.FindStringSubmatch(s); m != nil && m[0] == s {
				if p, declared := c.param(m[1]); declared && p.Type == "file" {
					val, given := vals[m[1]]
					if !given {
						continue
					}
					if err := writeFilePart(w, k, val.text, val.file); err != nil {
						return nil, "", err
					}
					continue
				}
			}
		}
		filled, keep := fill(top[k], vals, credential)
		if !keep {
			continue
		}
		field, ok := filled.(string)
		if !ok {
			var b []byte
			if b, err = json.Marshal(filled); err != nil {
				return nil, "", err
			}
			field = string(b)
		}
		if err := w.WriteField(k, field); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// writeFilePart writes one file parameter as a part of an upload: the
// body's key is the part's name, the path's base its file name, and its
// type is sniffed from what the file holds, as a client's upload goes.
func writeFilePart(w *multipart.Writer, key, path string, data []byte) error {
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", multipart.FileContentDisposition(key, filepath.Base(path)))
	h.Set("Content-Type", http.DetectContentType(data))
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}
