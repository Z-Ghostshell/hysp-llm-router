package usage

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ExtractTTSSpeechUnits returns input character count from a TTS JSON request body.
//
// Characters are counted as runes, not bytes: TTS vendors bill per character, so
// a byte count would overstate non-ASCII text roughly threefold (UTF-8 CJK).
// This is a request-side estimate; adapters whose vendor reports authoritative
// usage override it (see upstream.HeaderUpstreamUnits).
func ExtractTTSSpeechUnits(body []byte) *int64 {
	var req struct {
		Input string `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil
	}
	n := int64(utf8.RuneCountInString(req.Input))
	return &n
}

// ExtractImageUnits returns image count (n) from a JSON image generation request.
func ExtractImageUnits(body []byte) *int64 {
	var req struct {
		N *int `json:"n"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return int64Ptr(1)
	}
	if req.N == nil || *req.N < 1 {
		return int64Ptr(1)
	}
	return int64Ptr(int64(*req.N))
}

// ExtractImageEditsUnits returns image count from multipart edits or JSON body.
func ExtractImageEditsUnits(body []byte, contentType string) *int64 {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "multipart/form-data") {
		return extractImageEditsUnitsMultipart(body, contentType)
	}
	return ExtractImageUnits(body)
}

func extractImageEditsUnitsMultipart(body []byte, contentType string) *int64 {
	boundary, ok := parseMultipartBoundary(contentType)
	if !ok {
		return int64Ptr(1)
	}
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	n := int64(1)
	for {
		part, err := r.NextPart()
		if err != nil {
			break
		}
		name := strings.ToLower(strings.TrimSpace(part.FormName()))
		if name == "n" {
			buf, err := readAllLimited(part, 32)
			if err == nil {
				if v, err := strconv.ParseInt(strings.TrimSpace(string(buf)), 10, 64); err == nil && v >= 1 {
					n = v
				}
			}
		}
		_ = part.Close()
	}
	return &n
}

func parseMultipartBoundary(contentType string) (string, bool) {
	for _, seg := range strings.Split(contentType, ";") {
		seg = strings.TrimSpace(seg)
		if strings.HasPrefix(strings.ToLower(seg), "boundary=") {
			b := strings.TrimSpace(seg[len("boundary="):])
			b = strings.Trim(b, `"`)
			if b != "" {
				return b, true
			}
		}
	}
	return "", false
}

func readAllLimited(r interface{ Read([]byte) (int, error) }, max int) ([]byte, error) {
	buf := make([]byte, 0, max)
	tmp := make([]byte, max)
	for len(buf) < max {
		n, err := r.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
		}
		if err != nil {
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, err
		}
	}
	return buf, nil
}

// ExtractVideoSeconds parses requested duration from a video create request.
func ExtractVideoSeconds(seconds string) *int64 {
	seconds = strings.TrimSpace(seconds)
	if seconds == "" {
		return nil
	}
	v, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil || v < 0 {
		return nil
	}
	return &v
}

// ContentLengthInt parses a Content-Length header into int64.
func ContentLengthInt(header string) *int64 {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil
	}
	v, err := strconv.ParseInt(header, 10, 64)
	if err != nil || v < 0 {
		return nil
	}
	return &v
}

func int64Ptr(v int64) *int64 {
	p := v
	return &p
}
