package router

import (
	"bytes"
	"mime/multipart"
	"strings"
	"testing"
)

func TestRewriteMultipartModelField(t *testing.T) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	_ = mw.WriteField("model", "logical-m")
	w, err := mw.CreateFormFile("image", "pic.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte{0x89, 0x50})
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	origCT := mw.FormDataContentType()
	raw := b.Bytes()
	out, ct, err := RewriteMultipartFormField(raw, origCT, "model", "upstream-m")
	if err != nil {
		t.Fatal(err)
	}
	got, err := MultipartFormFieldValue(out, ct, "model")
	if err != nil {
		t.Fatal(err)
	}
	if got != "upstream-m" {
		t.Fatalf("model rewrite: got %q", got)
	}
	if strings.Contains(ct, " boundary=") == false || !strings.Contains(ct, "multipart/form-data") {
		t.Fatalf("unexpected ct: %q", ct)
	}
}
