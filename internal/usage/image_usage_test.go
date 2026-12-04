package usage

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseImageUsage_jsonAfterLargePayload(t *testing.T) {
	payload := []byte(`{"created":1,"data":[{"b64_json":"` + strings.Repeat("A", 200_000) + `"}],"usage":{"input_tokens":110,"output_tokens":4160,"total_tokens":4270,"input_tokens_details":{"image_tokens":80,"text_tokens":30,"cached_tokens":10,"cached_tokens_details":{"image_tokens":4,"text_tokens":6}},"output_tokens_details":{"image_tokens":4160}}}`)
	head, tail := splitImageCapture(payload)
	got := ParseImageUsage(head, tail)
	if !got.Extracted {
		t.Fatal("expected usage")
	}
	if got.InputTokens == nil || *got.InputTokens != 110 {
		t.Fatalf("input: %#v", got.InputTokens)
	}
	if got.OutputTokens == nil || *got.OutputTokens != 4160 {
		t.Fatalf("output: %#v", got.OutputTokens)
	}
	if got.ImageInputTokens == nil || *got.ImageInputTokens != 80 {
		t.Fatalf("image input: %#v", got.ImageInputTokens)
	}
	if got.CacheReadTokens == nil || *got.CacheReadTokens != 10 {
		t.Fatalf("cache: %#v", got.CacheReadTokens)
	}
	if got.ImageCachedTokens == nil || *got.ImageCachedTokens != 4 {
		t.Fatalf("image cache: %#v", got.ImageCachedTokens)
	}
	if got.ImageOutputTokens == nil || *got.ImageOutputTokens != 4160 {
		t.Fatalf("image output: %#v", got.ImageOutputTokens)
	}
	if got.TotalTokens == nil || *got.TotalTokens != 4270 {
		t.Fatalf("total: %#v", got.TotalTokens)
	}
}

func TestParseImageUsage_sseCompletedEvent(t *testing.T) {
	body := []byte("data: {\"type\":\"image_generation.partial_image\",\"b64_json\":\"" + strings.Repeat("B", 80_000) + "\"}\n\n" +
		"data: {\"type\":\"image_generation.completed\",\"usage\":{\"input_tokens\":12,\"output_tokens\":400,\"input_tokens_details\":{\"image_tokens\":2}}}\n\n")
	head, tail := splitImageCapture(body)
	got := ParseImageUsage(head, tail)
	if !got.Extracted || got.InputTokens == nil || *got.InputTokens != 12 {
		t.Fatalf("sse usage: extracted=%v input=%#v", got.Extracted, got.InputTokens)
	}
	if got.ImageOutputTokens == nil || *got.ImageOutputTokens != 400 {
		t.Fatalf("output defaults to image tokens: %#v", got.ImageOutputTokens)
	}
	if got.ImageCachedTokens == nil || *got.ImageCachedTokens != 0 {
		t.Fatalf("missing cached image tokens should be 0, got %#v", got.ImageCachedTokens)
	}
}

func TestParseImageUsage_missingDetailsTreatsOutputAsImage(t *testing.T) {
	body := []byte(`{"usage":{"input_tokens":5,"output_tokens":100}}`)
	got := ParseImageUsage(body, body)
	if got.ImageOutputTokens == nil || *got.ImageOutputTokens != 100 {
		t.Fatalf("image output: %#v", got.ImageOutputTokens)
	}
	if got.ImageInputTokens != nil {
		t.Fatalf("image input want nil, got %#v", got.ImageInputTokens)
	}
	if got.ImageCachedTokens == nil || *got.ImageCachedTokens != 0 {
		t.Fatalf("image cached: %#v", got.ImageCachedTokens)
	}
}

func TestParseImageUsage_noUsage(t *testing.T) {
	got := ParseImageUsage([]byte(`{"data":[]}`), []byte(`{"data":[]}`))
	if got.Extracted {
		t.Fatal("expected no usage")
	}
}

func TestAppendImageUsage_keepsTailAcrossChunks(t *testing.T) {
	tap := &proxyTapReader{
		captureUsage: true,
		headBuf:      make([]byte, 0, imageUsageHeadBytes),
		tailBuf:      make([]byte, 0, imageUsageTailBytes),
	}
	body := []byte(`{"data":[{"b64_json":"` + strings.Repeat("C", 90_000) + `"}],"usage":{"input_tokens":7,"output_tokens":9}}`)
	for len(body) > 0 {
		n := 1500
		if n > len(body) {
			n = len(body)
		}
		tap.appendImageUsage(body[:n])
		body = body[n:]
	}
	got := ParseImageUsage(tap.headBuf, tap.tailBuf)
	if !got.Extracted || got.InputTokens == nil || *got.InputTokens != 7 || got.OutputTokens == nil || *got.OutputTokens != 9 {
		t.Fatalf("chunked capture: %+v", got)
	}
	if len(tap.headBuf) != imageUsageHeadBytes {
		t.Fatalf("head len %d", len(tap.headBuf))
	}
	if len(tap.tailBuf) != imageUsageTailBytes {
		t.Fatalf("tail len %d", len(tap.tailBuf))
	}
}

func splitImageCapture(body []byte) (head, tail []byte) {
	tap := &proxyTapReader{
		captureUsage: true,
		headBuf:      make([]byte, 0, imageUsageHeadBytes),
		tailBuf:      make([]byte, 0, imageUsageTailBytes),
	}
	tap.appendImageUsage(body)
	return bytes.Clone(tap.headBuf), bytes.Clone(tap.tailBuf)
}
