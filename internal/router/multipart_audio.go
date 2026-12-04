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

// ExtractMultipartAudioModel reads the multipart form-data `model` field (OpenAI audio transcriptions).
func ExtractMultipartAudioModel(body []byte, contentType string) (string, error) {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return "", fmt.Errorf("missing Content-Type")
	}
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", fmt.Errorf("parse Content-Type: %w", err)
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return "", fmt.Errorf("multipart boundary missing")
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if strings.EqualFold(part.FormName(), "model") {
			b, rerr := io.ReadAll(part)
			_ = part.Close()
			if rerr != nil {
				return "", rerr
			}
			return strings.TrimSpace(string(b)), nil
		}
		_ = part.Close()
	}
	return "", fmt.Errorf("multipart: missing model field")
}

// RewriteMultipartAudioModel replaces the `model` field value with upstreamModel, preserving other parts and order.
func RewriteMultipartAudioModel(body []byte, contentType string, upstreamModel string) ([]byte, string, error) {
	_, params, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err != nil {
		return nil, "", fmt.Errorf("parse Content-Type: %w", err)
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return nil, "", fmt.Errorf("multipart boundary missing")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	modelWritten := false
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if strings.EqualFold(part.FormName(), "model") {
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			if !modelWritten {
				if err := mw.WriteField("model", upstreamModel); err != nil {
					return nil, "", err
				}
				modelWritten = true
			}
			continue
		}
		h := make(textproto.MIMEHeader)
		if cd := part.Header.Get("Content-Disposition"); cd != "" {
			h.Set("Content-Disposition", cd)
		}
		if ct := part.Header.Get("Content-Type"); ct != "" {
			h.Set("Content-Type", ct)
		}
		pw, werr := mw.CreatePart(h)
		if werr != nil {
			_ = part.Close()
			return nil, "", werr
		}
		if _, cerr := io.Copy(pw, part); cerr != nil {
			_ = part.Close()
			return nil, "", cerr
		}
		_ = part.Close()
	}
	if !modelWritten {
		_ = mw.Close()
		return nil, "", fmt.Errorf("multipart: missing model field")
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}
