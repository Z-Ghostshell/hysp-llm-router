package router

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

func cloneMIMEHeader(h textproto.MIMEHeader) textproto.MIMEHeader {
	if h == nil {
		return nil
	}
	out := make(textproto.MIMEHeader, len(h))
	for k, v := range h {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// MultipartFormFieldValue returns the first non-file field value with the given name, or ("", nil) when absent.
func MultipartFormFieldValue(body []byte, contentTypeHeader, field string) (string, error) {
	_, params, err := mime.ParseMediaType(strings.TrimSpace(contentTypeHeader))
	if err != nil {
		return "", err
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return "", fmt.Errorf("multipart: missing boundary")
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		name := p.FormName()
		isFile := p.FileName() != ""
		if name != field || isFile {
			_, _ = io.Copy(io.Discard, p)
			continue
		}
		b, err := io.ReadAll(p)
		return strings.TrimSpace(string(b)), err
	}
}

// RewriteMultipartFormField replaces the plaintext (non-file) part named field when present.
// Returns the original body/header when the field does not exist.
func RewriteMultipartFormField(body []byte, contentTypeHeader, field, newValue string) ([]byte, string, error) {
	_, params, err := mime.ParseMediaType(strings.TrimSpace(contentTypeHeader))
	if err != nil {
		return nil, "", err
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return nil, "", fmt.Errorf("multipart: missing boundary")
	}

	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	var out bytes.Buffer
	mw := multipart.NewWriter(&out)
	found := false

	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", err
		}
		name := p.FormName()
		slurp, err := io.ReadAll(p)
		if err != nil {
			return nil, "", err
		}
		hdr := cloneMIMEHeader(p.Header)
		w, err := mw.CreatePart(hdr)
		if err != nil {
			return nil, "", err
		}
		if name == field && p.FileName() == "" && !found {
			found = true
			_, err = io.WriteString(w, newValue)
		} else {
			_, err = w.Write(slurp)
		}
		if err != nil {
			return nil, "", err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	if !found {
		return body, contentTypeHeader, nil
	}
	newCT := "multipart/form-data; boundary=" + mw.Boundary()
	return out.Bytes(), newCT, nil
}
