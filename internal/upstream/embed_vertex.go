package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// forwardVertexAIEmbeddings converts an OpenAI /v1/embeddings request to the Vertex
// publishers/google/models/MODEL:predict body, and maps the response back to OpenAI shape.
func forwardVertexAIEmbeddings(ctx context.Context, client *http.Client, p config.ResolvedProvider, openAIBody []byte) (*http.Response, string, error) {
	if p.Kind != "vertexai-native" {
		return nil, "", fmt.Errorf("expected vertexai-native provider, got %q", p.Kind)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(openAIBody, &top); err != nil {
		return nil, "", fmt.Errorf("parse embeddings json: %w", err)
	}
	rawModel, ok := top["model"]
	if !ok {
		return nil, "", fmt.Errorf("missing model")
	}
	var model string
	if err := json.Unmarshal(rawModel, &model); err != nil || strings.TrimSpace(model) == "" {
		return nil, "", fmt.Errorf("invalid model field")
	}
	model = strings.TrimSpace(model)

	enc := top["encoding_format"]
	if len(enc) > 0 {
		var ef string
		_ = json.Unmarshal(enc, &ef)
		if strings.TrimSpace(ef) != "" && !strings.EqualFold(ef, "float") {
			return nil, "", fmt.Errorf("encoding_format %q is not supported for vertexai-native embeddings (use float or omit)", ef)
		}
	}

	rawIn, ok := top["input"]
	if !ok {
		return nil, "", fmt.Errorf("missing input")
	}
	texts, err := parseOpenAIEmbeddingInputs(rawIn)
	if err != nil {
		return nil, "", err
	}

	type predictReq struct {
		Instances  []map[string]any `json:"instances"`
		Parameters map[string]any   `json:"parameters,omitempty"`
	}
	inst := make([]map[string]any, 0, len(texts))
	for _, t := range texts {
		inst = append(inst, map[string]any{"content": t})
	}
	params := map[string]any{"autoTruncate": true}
	if dim, ok2 := top["dimensions"]; ok2 {
		var d int
		if err := json.Unmarshal(dim, &d); err == nil && d > 0 {
			params["outputDimensionality"] = d
		}
	}
	vertexBody, err := json.Marshal(predictReq{Instances: inst, Parameters: params})
	if err != nil {
		return nil, "", err
	}

	u := VertexAITextEmbeddingPredictURL(p.BaseURL, model)
	u = MergeProviderQuery(u, p)
	u = mergeQueryMap(u, map[string]string{"key": p.APIKey})
	urlForLog := URLForLog(u)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(vertexBody))
	if err != nil {
		return nil, urlForLog, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, urlForLog, err
	}
	if resp == nil {
		return nil, urlForLog, fmt.Errorf("nil response from vertex")
	}
	// Pass through non-2xx (with original body) for consistent upstream error handling.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, urlForLog, nil
	}
	outBody, derr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if derr != nil {
		return nil, urlForLog, fmt.Errorf("read vertex response: %w", derr)
	}
	openAIOut, convErr := vertexPredictEmbeddingsToOpenAI(model, outBody, len(texts))
	if convErr != nil {
		errPayload, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": convErr.Error(),
				"type":    "router_error",
			},
		})
		// Use 400 (not 5xx) so the engine does not treat this as a retriable upstream failure.
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(append(errPayload, '\n'))),
		}, urlForLog, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(openAIOut)),
	}, urlForLog, nil
}

func parseOpenAIEmbeddingInputs(raw json.RawMessage) ([]string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("empty input")
	}
	// String
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("empty input string")
		}
		return []string{s}, nil
	}
	// []string
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		if len(arr) == 0 {
			return nil, fmt.Errorf("empty input array")
		}
		for _, t := range arr {
			if strings.TrimSpace(t) == "" {
				return nil, fmt.Errorf("input array must not contain empty strings")
			}
		}
		return arr, nil
	}
	return nil, fmt.Errorf("input must be a string or a JSON array of strings")
}

type vertexEmbPredictions struct {
	Predictions []struct {
		Embeddings *struct {
			Values     []float64        `json:"values"`
			Statistics *json.RawMessage `json:"statistics"`
		} `json:"embeddings"`
	} `json:"predictions"`
}

func vertexPredictEmbeddingsToOpenAI(model string, vertexJSON []byte, want int) ([]byte, error) {
	var v vertexEmbPredictions
	if err := json.Unmarshal(vertexJSON, &v); err != nil {
		return nil, fmt.Errorf("parse vertex predict response: %w", err)
	}
	if len(v.Predictions) != want {
		return nil, fmt.Errorf("vertex returned %d predictions, expected %d", len(v.Predictions), want)
	}
	type embItem struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float64 `json:"embedding"`
	}
	var data []embItem
	for i, p := range v.Predictions {
		if p.Embeddings == nil || p.Embeddings.Values == nil {
			return nil, fmt.Errorf("prediction %d missing embeddings.values", i)
		}
		data = append(data, embItem{Object: "embedding", Index: i, Embedding: p.Embeddings.Values})
	}
	out := map[string]any{
		"object": "list",
		"data":   data,
		"model":  model,
	}
	return json.Marshal(out)
}
