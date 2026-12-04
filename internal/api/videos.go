package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// OpenAI-compatible video generation:
// - Vertex AI Veo: predictLongRunning / fetchPredictOperation
// - xAI: POST /v1/videos/generations + GET /v1/videos/{request_id}

type videoJobToken struct {
	Model   string `json:"m"`
	Op      string `json:"op"`
	Aff     string `json:"a,omitempty"`
	Created int64  `json:"c"`
	Seconds string `json:"s,omitempty"`
	Size    string `json:"z,omitempty"`
	Vendor  string `json:"v,omitempty"` // empty = vertex LRO; "xai" = xAI async job
}

type videoCreateFields struct {
	Model          string
	Prompt         string
	Size           string
	Seconds        string
	NegativePrompt string
	ImageBytesB64  string
	ImageMIME      string
}

func modelSupportsVertexVideo(idx *config.Index, logical string) bool {
	m, ok := idx.Models[logical]
	if !ok {
		return false
	}
	if !config.ModelHasVideoCapability(m) {
		return false
	}
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		if upstream.KindSupportsVertexPredictLRO(eff) {
			return true
		}
	}
	return false
}

func modelSupportsXAIVideo(idx *config.Index, logical string) bool {
	m, ok := idx.Models[logical]
	if !ok {
		return false
	}
	if !config.ModelHasVideoCapability(m) {
		return false
	}
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		if upstream.KindSupportsXAIVideo(eff) {
			return true
		}
	}
	return false
}

func videoCreateBackend(idx *config.Index, logical string) (string, error) {
	hasX := modelSupportsXAIVideo(idx, logical)
	hasV := modelSupportsVertexVideo(idx, logical)
	if hasX {
		return "xai", nil
	}
	if hasV {
		return "vertex", nil
	}
	return "", fmt.Errorf("model does not support OpenAI-compatible video generation (need video capability and kind xai or vertexai-native routing)")
}

func encodeVideoJobID(tok videoJobToken) (string, error) {
	raw, err := json.Marshal(tok)
	if err != nil {
		return "", err
	}
	return "video_" + base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeVideoJobID(id string) (videoJobToken, error) {
	s := strings.TrimSpace(id)
	s = strings.TrimPrefix(s, "video_")
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		b, err = base64.URLEncoding.DecodeString(s)
		if err != nil {
			return videoJobToken{}, fmt.Errorf("invalid video id")
		}
	}
	var tok videoJobToken
	if err := json.Unmarshal(b, &tok); err != nil {
		return videoJobToken{}, fmt.Errorf("invalid video id")
	}
	return tok, nil
}

func validVertexOperationName(op string) bool {
	op = strings.TrimSpace(op)
	return strings.HasPrefix(op, "projects/") && strings.Contains(op, "/operations/")
}

func validVideoJobToken(tok videoJobToken) bool {
	if strings.TrimSpace(tok.Model) == "" || strings.TrimSpace(tok.Op) == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(tok.Vendor), "xai") {
		return true
	}
	return validVertexOperationName(tok.Op)
}

func sizeToVeoAspect(size string) string {
	if strings.TrimSpace(size) == "" {
		return "16:9"
	}
	sl := strings.ToLower(strings.TrimSpace(size))
	if strings.HasSuffix(sl, "v") {
		return "9:16"
	}
	if strings.HasSuffix(sl, "p") && !strings.Contains(sl, ":") {
		return "16:9"
	}
	if strings.Contains(sl, ":") && !strings.Contains(sl, "x") {
		if sl == "16:9" || sl == "9:16" {
			return sl
		}
		parts := strings.Split(sl, ":")
		if len(parts) == 2 {
			a, e1 := strconv.ParseFloat(parts[0], 64)
			b, e2 := strconv.ParseFloat(parts[1], 64)
			if e1 == nil && e2 == nil && b != 0 {
				if a/b >= 1.0 {
					return "16:9"
				}
				return "9:16"
			}
		}
		return "16:9"
	}
	if strings.Contains(sl, "x") {
		parts := strings.Split(sl, "x")
		if len(parts) >= 2 {
			w, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			h, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if e1 == nil && e2 == nil {
				if w >= h {
					return "16:9"
				}
				return "9:16"
			}
		}
	}
	return "16:9"
}

func pickVeoDurationSeconds(secondsStr string) int {
	n := 8
	if strings.TrimSpace(secondsStr) != "" {
		if v, err := strconv.Atoi(strings.TrimSpace(secondsStr)); err == nil {
			n = v
		}
	}
	switch {
	case n <= 4:
		return 4
	case n <= 6:
		return 6
	default:
		return 8
	}
}

func normalizeInboundImageMIME(declared string, sample []byte) string {
	mt := strings.ToLower(strings.TrimSpace(declared))
	if mt != "" && strings.HasPrefix(mt, "image/") && !strings.Contains(mt, ";") {
		switch {
		case mt == "image/jpg" || strings.Contains(mt, "jpeg"):
			return "image/jpeg"
		case mt == "image/png":
			return "image/png"
		case mt == "image/webp":
			return "image/webp"
		case mt == "image/gif":
			return "image/gif"
		default:
			return "image/jpeg"
		}
	}
	if len(sample) > 0 {
		return normalizeInboundImageMIME(http.DetectContentType(sample), nil)
	}
	return "image/png"
}

func applyMultipartVideoImage(r *http.Request, out *videoCreateFields) {
	for _, field := range []string{"input_reference", "image", "file"} {
		fh, hdr, err := r.FormFile(field)
		if err != nil {
			continue
		}
		func() {
			defer func() { _ = fh.Close() }()
			b, err := io.ReadAll(io.LimitReader(fh, 48<<20))
			if err != nil || len(b) == 0 {
				return
			}
			mt := hdr.Header.Get("Content-Type")
			out.ImageMIME = normalizeInboundImageMIME(mt, b)
			out.ImageBytesB64 = base64.StdEncoding.EncodeToString(b)
		}()
		if out.ImageBytesB64 != "" {
			break
		}
	}
}

func applyJSONInlineVideoImage(raw map[string]json.RawMessage, out *videoCreateFields) {
	for _, key := range []string{"input_reference", "image"} {
		rm, ok := raw[key]
		if !ok || len(rm) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(rm, &s) != nil {
			continue
		}
		s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", ""), "\r", ""))
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "data:") {
			comma := strings.Index(s, ",")
			if comma <= 0 || comma >= len(s)-1 {
				continue
			}
			header := strings.TrimPrefix(strings.TrimSpace(s[:comma]), "data:")
			payload := strings.TrimSpace(s[comma+1:])
			contentType := header
			if semi := strings.Index(header, ";"); semi >= 0 {
				contentType = strings.TrimSpace(header[:semi])
			}
			rawBytes, err := base64.StdEncoding.DecodeString(payload)
			if err != nil {
				rawBytes, err = base64.RawURLEncoding.DecodeString(payload)
			}
			if err != nil || len(rawBytes) == 0 {
				continue
			}
			out.ImageMIME = normalizeInboundImageMIME(contentType, rawBytes)
			out.ImageBytesB64 = base64.StdEncoding.EncodeToString(rawBytes)
			return
		}
		clean := strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "\t", "")
		rawBytes, err := base64.StdEncoding.DecodeString(clean)
		if err != nil || len(rawBytes) == 0 {
			continue
		}
		maybeMime := ""
		for _, mimeKey := range []string{"image_mime_type", "input_reference_mime", "mime_type"} {
			if m := strings.TrimSpace(jsonStringField(raw, mimeKey)); m != "" {
				maybeMime = m
				break
			}
		}
		out.ImageMIME = normalizeInboundImageMIME(maybeMime, rawBytes)
		out.ImageBytesB64 = base64.StdEncoding.EncodeToString(rawBytes)
		return
	}
}

func parseVideoCreateRequest(r *http.Request) (videoCreateFields, error) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	switch {
	case strings.HasPrefix(ct, "application/json"):
		body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil {
			return videoCreateFields{}, err
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			return videoCreateFields{}, fmt.Errorf("json body: %w", err)
		}
		out := videoCreateFields{
			Model:          jsonStringField(raw, "model"),
			Prompt:         jsonStringField(raw, "prompt"),
			Size:           jsonStringField(raw, "size"),
			Seconds:        jsonStringField(raw, "seconds"),
			NegativePrompt: jsonStringField(raw, "negative_prompt"),
		}
		applyJSONInlineVideoImage(raw, &out)
		return out, nil
	case strings.HasPrefix(ct, "multipart/form-data"):
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			return videoCreateFields{}, err
		}
		out := videoCreateFields{
			Model:          strings.TrimSpace(r.FormValue("model")),
			Prompt:         strings.TrimSpace(r.FormValue("prompt")),
			Size:           strings.TrimSpace(r.FormValue("size")),
			Seconds:        strings.TrimSpace(r.FormValue("seconds")),
			NegativePrompt: strings.TrimSpace(r.FormValue("negative_prompt")),
		}
		applyMultipartVideoImage(r, &out)
		return out, nil
	default:
		return videoCreateFields{}, fmt.Errorf("unsupported Content-Type (use application/json or multipart/form-data)")
	}
}

func jsonStringField(raw map[string]json.RawMessage, key string) string {
	rm, ok := raw[key]
	if !ok || len(rm) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(rm, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(rm, &n) == nil {
		return strings.TrimSpace(n.String())
	}
	return ""
}

func buildVertexPredictBody(f videoCreateFields) ([]byte, error) {
	if strings.TrimSpace(f.Prompt) == "" {
		return nil, fmt.Errorf("missing prompt")
	}
	aspect := sizeToVeoAspect(f.Size)
	if aspect != "16:9" && aspect != "9:16" {
		aspect = "16:9"
	}
	dur := pickVeoDurationSeconds(f.Seconds)

	instance := map[string]any{"prompt": f.Prompt}
	if f.ImageBytesB64 != "" && f.ImageMIME != "" {
		instance["image"] = map[string]any{
			"bytesBase64Encoded": f.ImageBytesB64,
			"mimeType":           f.ImageMIME,
		}
	}
	params := map[string]any{
		"aspectRatio":      aspect,
		"durationSeconds":  dur,
		"personGeneration": "allow_adult",
	}
	if strings.TrimSpace(f.NegativePrompt) != "" {
		params["negativePrompt"] = strings.TrimSpace(f.NegativePrompt)
	}
	body := map[string]any{
		"instances":  []any{instance},
		"parameters": params,
	}
	return json.Marshal(body)
}

func pickXAIVideoDuration(secondsStr string) int {
	n := 8
	if strings.TrimSpace(secondsStr) != "" {
		if v, err := strconv.Atoi(strings.TrimSpace(secondsStr)); err == nil {
			n = v
		}
	}
	if n < 4 {
		return 4
	}
	if n > 60 {
		return 60
	}
	return n
}

func xaiResolutionFromSize(size string) string {
	s := strings.ToLower(strings.TrimSpace(size))
	if strings.Contains(s, "1080") {
		return "1080p"
	}
	return "720p"
}

func resolveVideoUpstreamModel(idx *config.Index, logical string) string {
	m := idx.Models[logical]
	name := logical
	if m.UpstreamModel != "" {
		name = m.UpstreamModel
	}
	for _, a := range m.Routing.Accounts {
		if strings.TrimSpace(a.UpstreamModel) != "" {
			return strings.TrimSpace(a.UpstreamModel)
		}
	}
	return name
}

func buildXAIVideoJSON(fields videoCreateFields, upstreamModel string) ([]byte, error) {
	if strings.TrimSpace(fields.Prompt) == "" {
		return nil, fmt.Errorf("missing prompt")
	}
	aspect := sizeToVeoAspect(fields.Size)
	dur := pickXAIVideoDuration(fields.Seconds)
	res := xaiResolutionFromSize(fields.Size)
	body := map[string]any{
		"model":        upstreamModel,
		"prompt":       fields.Prompt,
		"duration":     dur,
		"aspect_ratio": aspect,
		"resolution":   res,
	}
	if strings.TrimSpace(fields.NegativePrompt) != "" {
		body["negative_prompt"] = strings.TrimSpace(fields.NegativePrompt)
	}
	return json.Marshal(body)
}

func mergeXAIIntoVideoStatus(videoID string, tok videoJobToken, fetchJSON []byte) (map[string]any, error) {
	var root map[string]any
	if err := json.Unmarshal(fetchJSON, &root); err != nil {
		return nil, err
	}
	st := strings.ToLower(strings.TrimSpace(asString(root["status"])))
	switch st {
	case "done", "completed":
		return openAIVideoObject(videoID, tok, "completed", 100, nil), nil
	case "failed", "error":
		msg := asString(root["error"])
		if msg == "" {
			if errObj, ok := root["error"].(map[string]any); ok && errObj != nil {
				msg = asString(errObj["message"])
			}
		}
		if msg == "" {
			msg = "xAI video generation failed"
		}
		return openAIVideoObject(videoID, tok, "failed", 100, map[string]any{
			"message": msg,
			"type":    "video_generation_error",
		}), nil
	case "expired":
		return openAIVideoObject(videoID, tok, "failed", 100, map[string]any{
			"message": "request expired",
			"type":    "video_generation_error",
		}), nil
	default:
		return openAIVideoObject(videoID, tok, "in_progress", 50, nil), nil
	}
}

func xaiVideoURLFromStatusJSON(fetchJSON []byte) (string, error) {
	var root map[string]any
	if err := json.Unmarshal(fetchJSON, &root); err != nil {
		return "", err
	}
	st := strings.ToLower(strings.TrimSpace(asString(root["status"])))
	if st != "done" && st != "completed" {
		return "", fmt.Errorf("video not ready (status=%s)", st)
	}
	vid, _ := root["video"].(map[string]any)
	if vid == nil {
		return "", fmt.Errorf("missing video object in status")
	}
	u := strings.TrimSpace(asString(vid["url"]))
	if u == "" {
		return "", fmt.Errorf("missing video url")
	}
	return u, nil
}

func vertexPollProgress(op map[string]any) int {
	md, _ := op["metadata"].(map[string]any)
	if md == nil {
		return 0
	}
	for _, key := range []string{"progressPercentage", "progress_percent", "progress"} {
		switch v := md[key].(type) {
		case float64:
			return clampInt(int(v), 0, 99)
		case json.Number:
			f, _ := v.Float64()
			return clampInt(int(f), 0, 99)
		}
	}
	return 0
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func videoListFromFetchRoot(root map[string]any) []any {
	resp, _ := root["response"].(map[string]any)
	if resp == nil {
		resp, _ = root["result"].(map[string]any)
	}
	if resp == nil {
		return nil
	}
	if v, ok := resp["videos"].([]any); ok && len(v) > 0 {
		return v
	}
	if v, ok := resp["generatedVideos"].([]any); ok && len(v) > 0 {
		return v
	}
	return nil
}

func extractFirstVideoPayload(item map[string]any) (b64 string, uri string) {
	if b64 = strings.TrimSpace(asString(item["bytesBase64Encoded"])); b64 != "" {
		return b64, ""
	}
	nested, _ := item["video"].(map[string]any)
	if nested == nil {
		nested = item
	}
	if b64 = strings.TrimSpace(asString(nested["bytesBase64Encoded"])); b64 != "" {
		return b64, ""
	}
	uri = strings.TrimSpace(asString(nested["uri"]))
	if uri == "" {
		uri = strings.TrimSpace(asString(nested["gcsUri"]))
	}
	return "", uri
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	default:
		return ""
	}
}

func decodeVideoPayloadB64(b64 string) ([]byte, error) {
	s := strings.TrimSpace(b64)
	if s == "" {
		return nil, fmt.Errorf("empty video payload")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			raw, err = base64.URLEncoding.DecodeString(s)
			if err != nil {
				return nil, fmt.Errorf("decode base64 video: %w", err)
			}
		}
	}
	return raw, nil
}

func fetchVideoBytesFromURI(ctx context.Context, hc *http.Client, uri string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		slurp, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("download video: status %d: %s", resp.StatusCode, strings.TrimSpace(string(slurp)))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}

func openAIVideoObject(videoID string, tok videoJobToken, status string, progress int, errObj map[string]any) map[string]any {
	out := map[string]any{
		"id":         videoID,
		"object":     "video",
		"created_at": tok.Created,
		"status":     status,
		"model":      tok.Model,
	}
	if strings.TrimSpace(tok.Seconds) != "" {
		out["seconds"] = tok.Seconds
	}
	if strings.TrimSpace(tok.Size) != "" {
		out["size"] = tok.Size
	}
	if progress > 0 {
		out["progress"] = progress
	}
	if errObj != nil {
		out["error"] = errObj
	}
	return out
}

func mergeFetchIntoVideoStatus(videoID string, tok videoJobToken, fetchJSON []byte) (map[string]any, error) {
	var root map[string]any
	if err := json.Unmarshal(fetchJSON, &root); err != nil {
		return nil, err
	}
	if errObj, ok := root["error"].(map[string]any); ok && errObj != nil {
		msg := asString(errObj["message"])
		if msg == "" {
			msg = "upstream error"
		}
		return openAIVideoObject(videoID, tok, "failed", 0, map[string]any{
			"message": msg,
			"type":    "video_generation_error",
		}), nil
	}
	done, _ := root["done"].(bool)
	if !done {
		pr := vertexPollProgress(root)
		st := "queued"
		if pr > 0 {
			st = "in_progress"
		}
		return openAIVideoObject(videoID, tok, st, pr, nil), nil
	}
	if respErr, ok := root["response"].(map[string]any); ok && respErr != nil {
		if nested, ok := respErr["error"].(map[string]any); ok && nested != nil {
			msg := asString(nested["message"])
			if msg == "" {
				msg = "generation failed"
			}
			return openAIVideoObject(videoID, tok, "failed", 100, map[string]any{
				"message": msg,
				"type":    "video_generation_error",
			}), nil
		}
	}
	videos := videoListFromFetchRoot(root)
	if len(videos) == 0 {
		return openAIVideoObject(videoID, tok, "failed", 100, map[string]any{
			"message": "completed operation contained no video payload",
			"type":    "video_generation_error",
		}), nil
	}
	return openAIVideoObject(videoID, tok, "completed", 100, nil), nil
}

func (s *Server) handleVideosCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	reqStart := time.Now()
	fields, err := parseVideoCreateRequest(r)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	model := strings.TrimSpace(fields.Model)
	if model == "" {
		s.jsonError(w, http.StatusBadRequest, "missing model")
		return
	}
	backend, err := videoCreateBackend(s.idx, model)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))

	switch backend {
	case "xai":
		upstreamModel := resolveVideoUpstreamModel(s.idx, model)
		body, err := buildXAIVideoJSON(fields, upstreamModel)
		if err != nil {
			s.jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		resp, err := s.engine.RouteXAIVideoGenerations(ctx, model, body, affinityKey)
		if err != nil {
			s.log.Warn("videos xAI generations", "error", err)
			s.writeRouteError(w, err)
			return
		}
		upBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if err != nil {
			s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
			return
		}
		if resp.StatusCode != http.StatusOK {
			s.submitVideoCreateUsage(r, fields, resp.StatusCode, false, reqStart)
			s.jsonError(w, http.StatusBadGateway, fmt.Sprintf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(upBody))))
			return
		}
		var start map[string]any
		if err := json.Unmarshal(upBody, &start); err != nil {
			s.jsonError(w, http.StatusBadGateway, "upstream json: "+err.Error())
			return
		}
		reqID := strings.TrimSpace(asString(start["request_id"]))
		if reqID == "" {
			s.jsonError(w, http.StatusBadGateway, "upstream xAI response missing request_id")
			return
		}
		secStr := strings.TrimSpace(fields.Seconds)
		if secStr == "" {
			secStr = strconv.Itoa(pickXAIVideoDuration(""))
		}
		tok := videoJobToken{
			Model:   model,
			Op:      reqID,
			Vendor:  "xai",
			Aff:     strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)),
			Created: timeNowUnix(),
			Seconds: secStr,
			Size:    strings.TrimSpace(fields.Size),
		}
		videoID, err := encodeVideoJobID(tok)
		if err != nil {
			s.jsonError(w, http.StatusInternalServerError, "encode job")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if tok.Aff != "" {
			w.Header().Set(router.HeaderRouteAffinity, tok.Aff)
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(openAIVideoObject(videoID, tok, "queued", 0, nil))
		s.submitVideoCreateUsage(r, fields, http.StatusOK, true, reqStart)
		return
	}

	body, err := buildVertexPredictBody(fields)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp, err := s.engine.RouteVertexLRO(ctx, model, "predictLongRunning", body, affinityKey)
	if err != nil {
		s.log.Warn("videos predictLongRunning", "error", err)
		s.writeRouteError(w, err)
		return
	}
	upBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	_ = resp.Body.Close()
	if err != nil {
		s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.submitVideoCreateUsage(r, fields, resp.StatusCode, false, reqStart)
		s.jsonError(w, http.StatusBadGateway, fmt.Sprintf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(upBody))))
		return
	}

	var start map[string]any
	if err := json.Unmarshal(upBody, &start); err != nil {
		s.jsonError(w, http.StatusBadGateway, "upstream json: "+err.Error())
		return
	}
	opName := strings.TrimSpace(asString(start["name"]))
	if !validVertexOperationName(opName) {
		s.jsonError(w, http.StatusBadGateway, "upstream predictLongRunning missing valid operation name")
		return
	}

	secStr := strings.TrimSpace(fields.Seconds)
	if secStr == "" {
		secStr = strconv.Itoa(pickVeoDurationSeconds(""))
	}
	tok := videoJobToken{
		Model:   model,
		Op:      opName,
		Aff:     strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)),
		Created: timeNowUnix(),
		Seconds: secStr,
		Size:    strings.TrimSpace(fields.Size),
	}
	videoID, err := encodeVideoJobID(tok)
	if err != nil {
		s.jsonError(w, http.StatusInternalServerError, "encode job")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if tok.Aff != "" {
		w.Header().Set(router.HeaderRouteAffinity, tok.Aff)
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(openAIVideoObject(videoID, tok, "queued", 0, nil))
	s.submitVideoCreateUsage(r, fields, http.StatusOK, true, reqStart)
}

func timeNowUnix() int64 {
	return time.Now().Unix()
}

func (s *Server) handleVideosRetrieve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	videoID := strings.TrimSpace(r.PathValue("video_id"))
	if videoID == "" {
		s.jsonError(w, http.StatusBadRequest, "missing video id")
		return
	}
	tok, err := decodeVideoJobID(videoID)
	if err != nil || !validVideoJobToken(tok) {
		s.jsonError(w, http.StatusBadRequest, "invalid video id")
		return
	}
	if _, err := videoCreateBackend(s.idx, tok.Model); err != nil {
		s.jsonError(w, http.StatusBadRequest, "unknown video model")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	if affinityKey == "" {
		affinityKey = strings.TrimSpace(tok.Aff)
	}

	if strings.EqualFold(strings.TrimSpace(tok.Vendor), "xai") {
		resp, err := s.engine.RouteXAIVideoRetrieve(ctx, tok.Model, tok.Op, affinityKey)
		if err != nil {
			s.log.Warn("videos xAI retrieve", "error", err)
			s.writeRouteError(w, err)
			return
		}
		upBody, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		_ = resp.Body.Close()
		if err != nil {
			s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
			return
		}
		if resp.StatusCode != http.StatusOK {
			s.jsonError(w, http.StatusBadGateway, fmt.Sprintf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(upBody))))
			return
		}
		obj, err := mergeXAIIntoVideoStatus(videoID, tok, upBody)
		if err != nil {
			s.jsonError(w, http.StatusBadGateway, err.Error())
			return
		}
		if aff := strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)); aff != "" {
			w.Header().Set(router.HeaderRouteAffinity, aff)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(obj)
		return
	}

	fetchPayload, err := json.Marshal(map[string]string{"operationName": tok.Op})
	if err != nil {
		s.jsonError(w, http.StatusInternalServerError, "build fetch body")
		return
	}

	resp, err := s.engine.RouteVertexLRO(ctx, tok.Model, "fetchPredictOperation", fetchPayload, affinityKey)
	if err != nil {
		s.log.Warn("videos fetchPredictOperation", "error", err)
		s.writeRouteError(w, err)
		return
	}
	upBody, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	_ = resp.Body.Close()
	if err != nil {
		s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.jsonError(w, http.StatusBadGateway, fmt.Sprintf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(upBody))))
		return
	}

	obj, err := mergeFetchIntoVideoStatus(videoID, tok, upBody)
	if err != nil {
		s.jsonError(w, http.StatusBadGateway, err.Error())
		return
	}
	if aff := strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)); aff != "" {
		w.Header().Set(router.HeaderRouteAffinity, aff)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(obj)
}

func (s *Server) handleVideosContent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	videoID := strings.TrimSpace(r.PathValue("video_id"))
	if videoID == "" {
		s.jsonError(w, http.StatusBadRequest, "missing video id")
		return
	}
	tok, err := decodeVideoJobID(videoID)
	if err != nil || !validVideoJobToken(tok) {
		s.jsonError(w, http.StatusBadRequest, "invalid video id")
		return
	}
	if _, err := videoCreateBackend(s.idx, tok.Model); err != nil {
		s.jsonError(w, http.StatusBadRequest, "unknown video model")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Defaults.UpstreamTimeout)
	defer cancel()
	affinityKey := strings.TrimSpace(r.Header.Get(router.HeaderRouteAffinity))
	if affinityKey == "" {
		affinityKey = strings.TrimSpace(tok.Aff)
	}

	if strings.EqualFold(strings.TrimSpace(tok.Vendor), "xai") {
		resp, err := s.engine.RouteXAIVideoRetrieve(ctx, tok.Model, tok.Op, affinityKey)
		if err != nil {
			s.log.Warn("videos content xAI retrieve", "error", err)
			s.writeRouteError(w, err)
			return
		}
		upBody, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		_ = resp.Body.Close()
		if err != nil {
			s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
			return
		}
		if resp.StatusCode != http.StatusOK {
			s.jsonError(w, http.StatusBadGateway, fmt.Sprintf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(upBody))))
			return
		}
		videoURL, err := xaiVideoURLFromStatusJSON(upBody)
		if err != nil {
			s.jsonError(w, http.StatusConflict, "video is not ready; poll GET /v1/videos/{video_id} until status is completed")
			return
		}
		mp4, err := fetchVideoBytesFromURI(ctx, s.engine.HTTPClient(), videoURL)
		if err != nil || len(mp4) == 0 {
			s.jsonError(w, http.StatusBadGateway, "resolve video bytes: "+errToStr(err))
			return
		}
		if aff := strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)); aff != "" {
			w.Header().Set(router.HeaderRouteAffinity, aff)
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(mp4)
		return
	}

	fetchPayload, err := json.Marshal(map[string]string{"operationName": tok.Op})
	if err != nil {
		s.jsonError(w, http.StatusInternalServerError, "build fetch body")
		return
	}

	resp, err := s.engine.RouteVertexLRO(ctx, tok.Model, "fetchPredictOperation", fetchPayload, affinityKey)
	if err != nil {
		s.log.Warn("videos content fetchPredictOperation", "error", err)
		s.writeRouteError(w, err)
		return
	}
	upBody, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	_ = resp.Body.Close()
	if err != nil {
		s.jsonError(w, http.StatusBadGateway, "read upstream: "+err.Error())
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.jsonError(w, http.StatusBadGateway, fmt.Sprintf("upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(upBody))))
		return
	}

	statusObj, err := mergeFetchIntoVideoStatus(videoID, tok, upBody)
	if err != nil {
		s.jsonError(w, http.StatusBadGateway, err.Error())
		return
	}
	st, _ := statusObj["status"].(string)
	if st != "completed" {
		s.jsonError(w, http.StatusConflict, "video is not ready; poll GET /v1/videos/{video_id} until status is completed")
		return
	}

	var root map[string]any
	if err := json.Unmarshal(upBody, &root); err != nil {
		s.jsonError(w, http.StatusBadGateway, "upstream json")
		return
	}
	videos := videoListFromFetchRoot(root)
	if len(videos) == 0 {
		s.jsonError(w, http.StatusNotFound, "no video payload in completed operation")
		return
	}
	first, ok := videos[0].(map[string]any)
	if !ok {
		s.jsonError(w, http.StatusBadGateway, "unexpected video payload shape")
		return
	}
	b64, uri := extractFirstVideoPayload(first)
	var mp4 []byte
	switch {
	case b64 != "":
		mp4, err = decodeVideoPayloadB64(b64)
	case uri != "":
		mp4, err = fetchVideoBytesFromURI(ctx, s.engine.HTTPClient(), uri)
	default:
		err = fmt.Errorf("no inline bytes or uri on video object")
	}
	if err != nil || len(mp4) == 0 {
		s.jsonError(w, http.StatusBadGateway, "resolve video bytes: "+errToStr(err))
		return
	}

	if aff := strings.TrimSpace(resp.Header.Get(router.HeaderRouteAffinity)); aff != "" {
		w.Header().Set(router.HeaderRouteAffinity, aff)
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(mp4)
}

func errToStr(err error) string {
	if err == nil {
		return "unknown error"
	}
	return err.Error()
}
