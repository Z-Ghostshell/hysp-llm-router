package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func (s *Server) debugSinkForFailure(r *http.Request, reqBody []byte, success bool) *usage.DebugSink {
	if success || s.debug == nil {
		return nil
	}
	maxBytes := s.cfg.UsageTracking.DebugCapture.MaxBodyBytes
	if maxBytes <= 0 {
		maxBytes = usage.DefaultDebugMaxBodyBytes
	}
	return &usage.DebugSink{
		Recorder:     s.debug,
		RequestBody:  reqBody,
		MaxBodyBytes: maxBytes,
	}
}

func (s *Server) submitDebugRouteError(r *http.Request, endpoint usage.Endpoint, reqBody []byte, stream bool, err error) {
	if s.debug == nil || err == nil {
		return
	}
	acctID, keyID := usageIdentityFields(r)
	rec := usage.UsageRecord{
		Endpoint:   endpoint,
		Stream:     stream,
		StatusCode: 0,
		Success:    false,
		AccountID:  acctID,
		APIKeyID:   keyID,
	}
	if rl := router.RouteLogFrom(r.Context()); rl != nil {
		rec.RequestID = rl.RequestID
		rec.ProviderID = rl.ProviderID
		rec.ProviderKind = rl.ProviderKind
		rec.LogicalModel = rl.LogicalModel
		rec.UpstreamModel = rl.UpstreamModel
	}
	usage.SubmitDebugFailure(s.debug, rec, reqBody, nil, err.Error())
}

// takeUpstreamUnits reads and removes the internal unit-count header an adapter
// sets when the vendor reports authoritative billable units. Removing it here
// keeps the hint from leaking to clients via copyHeader.
func takeUpstreamUnits(resp *http.Response) (*int64, bool) {
	if resp == nil {
		return nil, false
	}
	raw := strings.TrimSpace(resp.Header.Get(upstream.HeaderUpstreamUnits))
	if raw == "" {
		return nil, false
	}
	resp.Header.Del(upstream.HeaderUpstreamUnits)
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return nil, false
	}
	return &n, true
}

func (s *Server) copyChatWithUsage(w http.ResponseWriter, r *http.Request, resp *http.Response, endpoint usage.Endpoint, path, model string, stream bool, start time.Time, reqBody []byte) {
	acctID, keyID := usageIdentityFields(r)
	base := usage.UsageRecord{
		Endpoint:   endpoint,
		Modality:   usage.ModalityLM,
		UnitKind:   usage.UnitKindTokens,
		Stream:     stream,
		StatusCode: resp.StatusCode,
		Success:    resp.StatusCode >= 200 && resp.StatusCode < 300,
		AccountID:  acctID,
		APIKeyID:   keyID,
	}
	var rl *router.RouteLog
	if rl = router.RouteLogFrom(r.Context()); rl != nil {
		base.RequestID = rl.RequestID
		base.ProviderID = rl.ProviderID
		base.ProviderKind = rl.ProviderKind
		base.LogicalModel = rl.LogicalModel
		base.UpstreamModel = rl.UpstreamModel
		base.QueueWaitMs = rl.QueueWaitMs
		base.UpstreamHeadersMs = rl.UpstreamHeadersMs
	}
	inner := maybeWrapStreamProgress(resp.Body, s.log, path, model, resp, inboundReqID(r))
	out := usage.WrapTap(inner, s.usage, base, start, rl, stream, s.debugSinkForFailure(r, reqBody, base.Success))
	defer func() { _ = out.Close() }()
	copyHeader(w.Header(), resp.Header)
	setQueueWaitHeader(w, rl)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, out)
}

func (s *Server) copyModalityWithUsage(
	w http.ResponseWriter,
	r *http.Request,
	resp *http.Response,
	endpoint usage.Endpoint,
	start time.Time,
	units *int64,
	unitSecondary *int64,
	reqBody []byte,
) {
	acctID, keyID := usageIdentityFields(r)
	// An adapter may report an authoritative unit count from the vendor (e.g.
	// Volcengine's billable text_words), which beats the request-side estimate.
	if reported, ok := takeUpstreamUnits(resp); ok {
		units = reported
	}
	base := usage.UsageRecord{
		Endpoint:      endpoint,
		Modality:      usage.ModalityForEndpoint(endpoint),
		UnitKind:      usage.UnitKindForEndpoint(endpoint),
		Units:         units,
		UnitSecondary: unitSecondary,
		StatusCode:    resp.StatusCode,
		Success:       resp.StatusCode >= 200 && resp.StatusCode < 300,
		AccountID:     acctID,
		APIKeyID:      keyID,
	}
	var rl *router.RouteLog
	if rl = router.RouteLogFrom(r.Context()); rl != nil {
		base.RequestID = rl.RequestID
		base.ProviderID = rl.ProviderID
		base.ProviderKind = rl.ProviderKind
		base.LogicalModel = rl.LogicalModel
		base.UpstreamModel = rl.UpstreamModel
		base.QueueWaitMs = rl.QueueWaitMs
		base.UpstreamHeadersMs = rl.UpstreamHeadersMs
	}
	if unitSecondary == nil {
		base.UnitSecondary = usage.ContentLengthInt(resp.Header.Get("Content-Length"))
	}
	out := usage.WrapProxyTap(resp.Body, s.usage, base, start, rl, s.debugSinkForFailure(r, reqBody, base.Success))
	defer func() { _ = out.Close() }()
	copyHeader(w.Header(), resp.Header)
	setQueueWaitHeader(w, rl)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, out)
}

func setQueueWaitHeader(w http.ResponseWriter, rl *router.RouteLog) {
	if rl == nil || rl.QueueWaitMs <= 0 {
		return
	}
	w.Header().Set("X-Router-Queue-Wait-Ms", strconv.FormatInt(rl.QueueWaitMs, 10))
}

// videoUsageInput is the handler-side description of one video generation.
// UnitSecondary is seconds only; it is never filled from Content-Length.
type videoUsageInput struct {
	LogicalModel string
	Seconds      *int64
	StatusCode   int
	Success      bool
	Start        time.Time
	Meta         map[string]any
}

func buildVideoUsageRecord(r *http.Request, in videoUsageInput) usage.UsageRecord {
	one := int64(1)
	acctID, keyID := usageIdentityFields(r)
	rec := usage.UsageRecord{
		Endpoint:      usage.EndpointVideos,
		Modality:      usage.ModalityVideo,
		UnitKind:      usage.UnitKindVideos,
		Units:         &one,
		UnitSecondary: in.Seconds,
		StatusCode:    in.StatusCode,
		Success:       in.Success,
		LogicalModel:  in.LogicalModel,
		AccountID:     acctID,
		APIKeyID:      keyID,
	}
	if len(in.Meta) > 0 {
		if raw, err := json.Marshal(in.Meta); err == nil {
			rec.UsageJSON = raw
		}
	}
	if rl := router.RouteLogFrom(r.Context()); rl != nil {
		rec.RequestID = rl.RequestID
		rec.ProviderID = rl.ProviderID
		rec.ProviderKind = rl.ProviderKind
		if rec.LogicalModel == "" {
			rec.LogicalModel = rl.LogicalModel
		}
		rec.UpstreamModel = rl.UpstreamModel
		rec.QueueWaitMs = rl.QueueWaitMs
		rec.UpstreamHeadersMs = rl.UpstreamHeadersMs
	}
	if !in.Start.IsZero() {
		rec.TotalMs = time.Since(in.Start).Milliseconds()
	}
	return rec
}

func (s *Server) submitVideoUsage(r *http.Request, in videoUsageInput) {
	if s == nil || s.usage == nil {
		return
	}
	usage.SubmitRecord(s.usage, buildVideoUsageRecord(r, in))
}

func (s *Server) submitVideoCreateUsage(r *http.Request, fields videoCreateFields, statusCode int, success bool, start time.Time) {
	s.submitVideoUsage(r, videoUsageInput{
		LogicalModel: fields.Model,
		Seconds:      usage.ExtractVideoSeconds(fields.Seconds),
		StatusCode:   statusCode,
		Success:      success,
		Start:        start,
	})
}
