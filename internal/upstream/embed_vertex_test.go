package upstream

import (
	"strings"
	"testing"
)

func TestParseOpenAIEmbeddingInputs(t *testing.T) {
	raw := []byte(`"hello"`)
	s, err := parseOpenAIEmbeddingInputs(raw)
	if err != nil || len(s) != 1 || s[0] != "hello" {
		t.Fatalf("string: %v %v", s, err)
	}
	raw2 := []byte(`["a","b"]`)
	s2, err := parseOpenAIEmbeddingInputs(raw2)
	if err != nil || len(s2) != 2 {
		t.Fatalf("array: %v %v", s2, err)
	}
}

func TestVertexPredictEmbeddingsToOpenAI(t *testing.T) {
	v := []byte(`{"predictions":[{"embeddings":{"values":[0.1,0.2]}}]}`)
	b, err := vertexPredictEmbeddingsToOpenAI("gemini-embedding-001", v, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"embedding"`) || !strings.Contains(string(b), "gemini-embedding-001") {
		t.Fatalf("bad json: %s", b)
	}
}
