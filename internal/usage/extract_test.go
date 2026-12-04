package usage

import "testing"

func TestExtractTTSSpeechUnits(t *testing.T) {
	body := []byte(`{"input":"hello","model":"tts-1"}`)
	u := ExtractTTSSpeechUnits(body)
	if u == nil || *u != 5 {
		t.Fatalf("units=%v", u)
	}
}

func TestExtractTTSSpeechUnits_countsRunesNotBytes(t *testing.T) {
	// TTS vendors bill per character; a byte count would treble CJK text.
	// The multi-byte input is the subject of this test, not incidental data:
	// with ASCII, rune and byte counts coincide and the regression is invisible.
	body := []byte(`{"input":"你好世界","model":"doubao-seed-tts-2.0"}`)
	u := ExtractTTSSpeechUnits(body)
	if u == nil || *u != 4 {
		t.Fatalf("units=%v, want 4 characters (not 12 bytes)", u)
	}
}

func TestExtractImageUnits(t *testing.T) {
	body := []byte(`{"prompt":"cat","n":3}`)
	u := ExtractImageUnits(body)
	if u == nil || *u != 3 {
		t.Fatalf("units=%v", u)
	}
	u = ExtractImageUnits([]byte(`{"prompt":"cat"}`))
	if u == nil || *u != 1 {
		t.Fatalf("default units=%v", u)
	}
}

func TestExtractVideoSeconds(t *testing.T) {
	u := ExtractVideoSeconds("8")
	if u == nil || *u != 8 {
		t.Fatalf("seconds=%v", u)
	}
	if ExtractVideoSeconds("") != nil {
		t.Fatal("empty should be nil")
	}
}

func TestContentLengthInt(t *testing.T) {
	u := ContentLengthInt("1024")
	if u == nil || *u != 1024 {
		t.Fatalf("cl=%v", u)
	}
}
