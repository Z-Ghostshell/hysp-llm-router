package config

import (
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"
)

// Config is the top-level YAML document for hysp-llm-router.
type Config struct {
	Server        ServerConfig      `yaml:"server"`
	Router        RouterAuth        `yaml:"router"`
	Database      DatabaseConfig    `yaml:"database"`
	AccountKeys   AccountKeysConfig `yaml:"account_keys"`
	Defaults      Defaults          `yaml:"defaults"`
	UsageTracking UsageTracking     `yaml:"usage_tracking"`
	Cluster       Cluster           `yaml:"cluster"`
	Observability Observability     `yaml:"observability"`
	Providers     []Provider        `yaml:"providers"`
	// QuotaDefsFile names a YAML file (relative to this config) holding the
	// provider catalog and quota table shared by every instance. See
	// resolveQuotaDefsFile.
	QuotaDefsFile string `yaml:"quota_defs_file"`
	// Quotas declares upstream rate-limit boundaries by key. Entries merged
	// from QuotaDefsFile land here too.
	Quotas map[string]QuotaDef `yaml:"quotas"`
	// QuotaOverrides lets this instance deviate from a shared quota's local
	// protection defaults (concurrency and queue depth only).
	QuotaOverrides      map[string]QuotaOverride `yaml:"quota_overrides"`
	CapabilityProfiles  map[string][]string      `yaml:"capability_profiles"`
	SpeechVoiceProfiles map[string][]SpeechVoice `yaml:"speech_voice_profiles"`
	// SpeechVoiceProfilesFiles lists extra YAML files whose contents are merged
	// into SpeechVoiceProfiles at load time. Paths are relative to the main config
	// file. Each file holds a bare `<profile id>: [voices…]` map (no wrapper key).
	// Use it to keep large vendor catalogs out of the main config.
	SpeechVoiceProfilesFiles []string `yaml:"speech_voice_profiles_files"`
	// SpeechParamProfiles are reusable vendor-scoped TTS synthesis defaults
	// referenced by speech_params_profile on a model row.
	SpeechParamProfiles map[string]SpeechParams `yaml:"speech_param_profiles"`
	Models              map[string]Model        `yaml:"models"`
	EmbeddingModels     map[string]Model        `yaml:"embedding_models"`
	Catalog             Catalog                 `yaml:"catalog"`
	// ProviderWorkspaces is the provider plane for the consolidated voice registry:
	// vendor-side workspaces/accounts where cloned/designed voices physically live.
	ProviderWorkspaces []ProviderWorkspace `yaml:"provider_workspaces"`
}

// ServerConfig is HTTP listen addresses.
type ServerConfig struct {
	Listen        string `yaml:"listen"`         // e.g. ":8080"; GET /metrics is always on this server
	MetricsListen string `yaml:"metrics_listen"` // optional second listener for the same /metrics handler only
	// CORSOrigins lists allowed browser Origins (exact match). Use "*" to allow any origin.
	// If the field is omitted (nil), CORS defaults to ["*"]. Set cors_origins: [] to disable CORS.
	CORSOrigins []string `yaml:"cors_origins"`
}

// RouterAuth gates inbound requests to the router itself (optional).
type RouterAuth struct {
	APIKeyEnv string `yaml:"api_key_env"` // if set, require Bearer or x-api-key
	// AdminAPIKeyEnv names an environment variable; if set, enables GET /v1/admin/* (overview) with that key.
	AdminAPIKeyEnv string `yaml:"admin_api_key_env"`
}

// Defaults holds global timeouts.
type Defaults struct {
	UpstreamTimeout time.Duration `yaml:"upstream_timeout"` // HTTP handler deadline for the whole routed request (headers + full body, including streaming copy to client)
	FallbackTimeout time.Duration `yaml:"fallback_timeout"` // streaming only: max wait for first response-body byte before trying next account; 0 = unset
	// BreakerCooldown is the default duration to skip an account after a 429 (per-account override in routing.accounts).
	BreakerCooldown time.Duration `yaml:"breaker_cooldown"`

	RealtimeDialTimeout time.Duration `yaml:"realtime_dial_timeout"` // upstream WS handshake deadline (default 10s)
	RealtimeMaxDuration time.Duration `yaml:"realtime_max_duration"` // hard session cap (default 30m)
	RealtimeIdleTimeout time.Duration `yaml:"realtime_idle_timeout"` // close if no frames in this period (default 5m)
	RealtimeMaxMsgSize  int64         `yaml:"realtime_max_msg_size"` // max WebSocket frame bytes (default 4 MB)
}

// DatabaseConfig holds shared Postgres settings for usage tracking and account keys.
type DatabaseConfig struct {
	DSNEnv string `yaml:"dsn_env"`
}

// AccountKeysConfig enables multi-tenant API key management.
type AccountKeysConfig struct {
	Enabled bool `yaml:"enabled"`
}

// DebugCapture configures failure-only raw request/response persistence.
type DebugCapture struct {
	Enabled      bool          `yaml:"enabled"`
	MaxBodyBytes int64         `yaml:"max_body_bytes"` // per-side cap; default 20 MiB
	Retention    time.Duration `yaml:"retention"`      // default 72h
}

// VideoTasksConfig tracks async MiniMax H3 jobs after create returns a task id.
// Enabled is nil when omitted, which means on whenever usage tracking itself is on.
type VideoTasksConfig struct {
	Enabled      *bool         `yaml:"enabled"`
	PollInterval time.Duration `yaml:"poll_interval"` // default 30s
	BatchSize    int           `yaml:"batch_size"`    // default 100, max 200
	MaxTrackAge  time.Duration `yaml:"max_track_age"` // default 24h
}

// On reports whether video task tracking should run. An omitted flag defaults to on.
func (v VideoTasksConfig) On() bool {
	if v.Enabled == nil {
		return true
	}
	return *v.Enabled
}

// UsageTracking configures token usage persistence to Postgres.
type UsageTracking struct {
	Enabled      bool             `yaml:"enabled"`
	DSNEnv       string           `yaml:"dsn_env"`       // deprecated: use database.dsn_env
	RawBodyMode  string           `yaml:"raw_body_mode"` // always | on_failure (default) | never
	DebugCapture DebugCapture     `yaml:"debug_capture"`
	VideoTasks   VideoTasksConfig `yaml:"video_tasks"`
}

// Provider is a virtual account (credential + base URL).
type Provider struct {
	ID              string `yaml:"id"`
	Kind            string `yaml:"kind"` // openai, anthropic, google, google-native, vertexai, vertexai-native, vertex-ai, inworld, ltx, minimax, xai, elevenlabs
	BaseURL         string `yaml:"base_url"`
	APIKeyEnv       string `yaml:"api_key_env"`
	ProjectID       string `yaml:"project_id"`        // vertexai kind only: GCP project ID for project-scoped endpoint
	Location        string `yaml:"location"`          // vertexai kind only: GCP location (default: global)
	RealtimeBaseURL string `yaml:"realtime_base_url"` // WebSocket URL for realtime models (default derived from kind)
	// EndpointMode: "openai" (default) = OpenAI-compatible URL construction and ?model= for realtime.
	// "configured" = realtime uses base_url (or realtime_base_url) + query only (e.g. Azure deployment=); HTTP OpenAI endpoints still append path suffixes onto base_url.
	EndpointMode string `yaml:"endpoint_mode"`
	// AuthHeader: "bearer" (default) = Authorization: Bearer; "api-key" = api-key header; "basic" = Authorization: Basic (Inworld); "xi-api-key" = xi-api-key header (ElevenLabs).
	// Controls how the API key is sent to this provider for all upstream connections (HTTP and WebSocket).
	AuthHeader string `yaml:"auth_header"`
	// HTTP1Only forces HTTP/1.1 (disables HTTP/2 ALPN negotiation). Some hosts return errors on h2 (e.g. Azure WebSocket upgrade).
	HTTP1Only bool `yaml:"http1_only"`
	// Query optional query keys merged into upstream HTTP URLs (e.g. Azure OpenAI api-version). Omit or leave values empty to skip a key.
	Query map[string]string `yaml:"query"`
}

// SpeechVoice is a static TTS voice id advertised by GET /v1/audio/voices for a logical model (inline YAML speech_voices or resolved speech_voice_profiles).
// IDs must match values accepted by POST /v1/audio/speech voice on your upstream (e.g. OpenAI/Azure deployment).
// Alternatively a single row may set Adapter (e.g. inworld) without id to fetch voices at runtime from the upstream vendor API.
type SpeechVoice struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`        // optional display label; defaults to id
	Description string `yaml:"description"` // optional; returned in JSON when non-empty
	// Group is an optional catalog partition within one profile (e.g. Doubao
	// seed-tts-2.0: base | icl | multilingual). Discovery UIs use it to filter
	// without mixing vendor tables; synthesis ignores it.
	Group     string   `yaml:"group"`
	Adapter   string   `yaml:"adapter"`   // dynamic catalog: single-row only (e.g. inworld); omit id when set
	Languages []string `yaml:"languages"` // optional query params for list-voices APIs (Inworld ?languages=)
}

// Model maps a logical model id to upstream routing.
type Model struct {
	UpstreamModel   string         `yaml:"upstream_model"`
	AllowFallbacks  *bool          `yaml:"allow_fallbacks"`  // default true if nil
	FallbackTimeout *time.Duration `yaml:"fallback_timeout"` // overrides defaults.fallback_timeout
	Routing         Routing        `yaml:"routing"`
	Fallback        []string       `yaml:"fallback"` // other logical model ids
	// Capabilities lists dashboard/API exposure (chat, realtime, image, …). Set inline or via capabilities_profile.
	Capabilities []string `yaml:"capabilities"`
	// CapabilitiesProfile names an entry in top-level capability_profiles (exactly one of capabilities vs profile).
	CapabilitiesProfile string `yaml:"capabilities_profile"`
	// ClientAPIs optionally declares inbound client API ids (openai_chat, openai_responses, openai_images, openai_videos, ltx_native, minimax_video, openai_audio_speech, openai_audio_transcriptions, gemini_native, anthropic_messages, openai_realtime).
	// When set, must match what routing.accounts can serve; GET /v1/models lists only these (when non-empty).
	ClientAPIs []string `yaml:"client_apis"`
	// InputModalities lists accepted chat request input modalities for catalog
	// consumers (text, image, audio, video). This is chat message input only —
	// not TTS/STT/Veo capabilities (those use capabilities: [audio|video]).
	InputModalities []string `yaml:"input_modalities"`
	// SpeechVoices optional curated list for GET /v1/audio/voices?model=<logical>; omit or empty means no catalog rows (still returns 200 with data: []).
	//
	// Discovery metadata only: POST /v1/audio/speech forwards whatever `voice` the
	// caller sends, so an uncatalogued (e.g. newly released) voice still works.
	SpeechVoices []SpeechVoice `yaml:"speech_voices"`
	// SpeechVoicesProfile names an entry in top-level speech_voice_profiles (exactly one of speech_voices vs profile when using a shared catalog).
	// Profiles may be defined inline or pulled in via speech_voice_profiles_files.
	SpeechVoicesProfile string `yaml:"speech_voices_profile"`
	// SpeechVoicesAdapter is set at load time when speech_voices contains a single adapter row (e.g. [{adapter: inworld}]).
	SpeechVoicesAdapter string `yaml:"-"`
	// SpeechVoicesAdapterLanguages optional languages forwarded to upstream list-voices (Inworld repeated query keys).
	SpeechVoicesAdapterLanguages []string `yaml:"-"`
	// RequestFixups lists opt-in request body rewrites applied before forwarding.
	// Supported: "normalize_chat_custom_tools".
	RequestFixups []string `yaml:"request_fixups"`
	// SpeechParams holds vendor-scoped TTS synthesis defaults for POST /v1/audio/speech
	// (operational knobs such as sample rate, language and text filtering). Standard
	// OpenAI request fields always win over these; see docs/volcengine-tts-adapter.md.
	SpeechParams SpeechParams `yaml:"speech_params"`
	// SpeechParamsProfile names an entry in top-level speech_param_profiles
	// (mutually exclusive with inline speech_params).
	SpeechParamsProfile string `yaml:"speech_params_profile"`
}

// SupportedRequestFixups is the allowlist of request_fixups values.
var SupportedRequestFixups = map[string]struct{}{
	"normalize_chat_custom_tools": {},
}

// HasRequestFixup reports whether the model enables a named request fixup.
func (m Model) HasRequestFixup(name string) bool {
	for _, f := range m.RequestFixups {
		if f == name {
			return true
		}
	}
	return false
}

// Routing selects provider accounts for a logical model.
type Routing struct {
	Strategy string         `yaml:"strategy"` // round_robin, weighted, random, pin
	Accounts []AccountEntry `yaml:"accounts"`
}

// AccountEntry references a provider id with optional weight and upstream model override.
type AccountEntry struct {
	Provider       string `yaml:"provider"`
	Weight         int    `yaml:"weight"`
	UpstreamModel  string `yaml:"upstream_model"`  // optional: overrides model.upstream_model for this account only
	MaxConcurrency int    `yaml:"max_concurrency"` // max in-flight requests; 0 = unlimited
	QueueCapacity  int    `yaml:"queue_capacity"`  // max requests waiting for a slot; 0 = unlimited
	// MaxRPM is a sliding-window request-rate limit (starts per window).
	// 0 = unlimited; excess requests wait in the admission queue.
	MaxRPM int `yaml:"max_rpm"`
	// RPMWindow is the sliding window length for MaxRPM. 0 = default 60s.
	RPMWindow time.Duration `yaml:"rpm_window"`
	// MaxTPM is a sliding-window token-rate limit. 0 = unlimited (default).
	// Only valid on models that report token usage (openai_chat, openai_responses, anthropic_messages).
	MaxTPM int64 `yaml:"max_tpm"`
	// TPMWindow is the sliding window length for MaxTPM. 0 = default 60s.
	TPMWindow time.Duration `yaml:"tpm_window"`
	// TPMEstimate optional knobs for pre-request token estimation. Omitted fields use defaults.
	TPMEstimate TPMEstimateConfig `yaml:"tpm_estimate"`
	// BreakerCooldown overrides defaults.breaker_cooldown for this account; 0 = use default.
	BreakerCooldown time.Duration `yaml:"breaker_cooldown"`
	// Kind optionally overrides Provider.Kind for this account (e.g. vertexai vs vertexai-native on the same credentials).
	Kind string `yaml:"kind"`
	// Quota names the upstream rate-limit boundary this row draws on. Rows that
	// share a key share one admission gate and one set of sliding windows —
	// which is what two client APIs hitting the same Vertex project × region ×
	// base model actually do. Empty means "a boundary of its own"; see
	// DefaultQuotaKey.
	Quota string `yaml:"quota"`
}

// TPMEstimateConfig controls how Gate estimates tokens before a response reports usage.
type TPMEstimateConfig struct {
	BytesPerToken float64 `yaml:"bytes_per_token"` // cold-start bytes/token; 0 = 4
	PenaltyRatio  float64 `yaml:"penalty_ratio"`   // unused-usage fallback: tokens = bytes * ratio; 0 = 1
	DefaultOutput int     `yaml:"default_output"`  // output estimate when max_tokens absent; 0 = 512
	MinSamples    int     `yaml:"min_samples"`     // EWMA warm-up; 0 = 5
	EWMAAlpha     float64 `yaml:"ewma_alpha"`      // (0,1]; 0 = 0.2
}

// Catalog lists candidates for model: auto resolution.
type Catalog struct {
	Auto []CatalogEntry `yaml:"auto"`
}

// CatalogEntry is one row in the auto catalog with sort metadata.
type CatalogEntry struct {
	Model         string  `yaml:"model"`
	Price         float64 `yaml:"price"`
	Latency       float64 `yaml:"latency"`
	ContextWindow int64   `yaml:"context_window"` // optional; used when sort includes context_window
}

// ResolvedProvider is a provider with API key material loaded from the environment.
type ResolvedProvider struct {
	Provider
	APIKey string
}

// EffectiveEndpointMode returns openai or configured after load-time normalization.
func EffectiveEndpointMode(p *Provider) string {
	if p == nil {
		return "openai"
	}
	switch strings.ToLower(strings.TrimSpace(p.EndpointMode)) {
	case "configured":
		return "configured"
	default:
		return "openai"
	}
}

// ProviderIsMistralOCREndpoint reports whether a configured openai provider targets Azure Mistral OCR.
func ProviderIsMistralOCREndpoint(p Provider) bool {
	if p.Kind != "openai" || EffectiveEndpointMode(&p) != "configured" {
		return false
	}
	return strings.Contains(strings.ToLower(strings.TrimSpace(p.BaseURL)), "/ocr")
}

// ModelHasOCRCapability reports whether YAML capabilities include ocr (after profile resolution).
func ModelHasOCRCapability(m Model) bool {
	for _, c := range m.Capabilities {
		if strings.EqualFold(strings.TrimSpace(c), "ocr") {
			return true
		}
	}
	return false
}

// Index builds lookup maps and validates references.
func (c *Config) Index() (*Index, error) {
	if c.Models == nil {
		c.Models = map[string]Model{}
	}
	if c.EmbeddingModels == nil {
		c.EmbeddingModels = map[string]Model{}
	}
	for mid := range c.Models {
		if _, dup := c.EmbeddingModels[mid]; dup {
			return nil, fmt.Errorf("model id %q appears in both models and embedding_models", mid)
		}
	}

	idx := &Index{
		Providers:       make(map[string]ResolvedProvider),
		Models:          c.Models,
		EmbeddingModels: c.EmbeddingModels,
		Catalog:         c.Catalog,
	}
	resolvedWorkspaces, err := resolveProviderWorkspaces(c.ProviderWorkspaces)
	if err != nil {
		return nil, err
	}
	idx.ProviderWorkspaces = resolvedWorkspaces
	idx.ProviderWorkspaceOrder = make([]string, 0, len(resolvedWorkspaces))
	for _, w := range c.ProviderWorkspaces {
		id := strings.TrimSpace(w.ID)
		if _, ok := resolvedWorkspaces[id]; !ok {
			continue
		}
		idx.ProviderWorkspaceOrder = append(idx.ProviderWorkspaceOrder, id)
	}
	declared := make(map[string]struct{}, len(c.Providers))
	for _, p := range c.Providers {
		declared[strings.TrimSpace(p.ID)] = struct{}{}
	}
	if err := c.validateQuotaDefs(declared); err != nil {
		return nil, err
	}
	referenced := c.referencedProviders()
	for _, p := range c.Providers {
		p, err := normalizeProvider(p)
		if err != nil {
			return nil, err
		}
		if !referenced[p.ID] {
			// Nothing routes to this account here. Another instance may be
			// using it, so reading its credential is not this instance's job.
			slog.Debug("config.provider_unreferenced", "provider", p.ID)
			continue
		}
		var key string
		if strings.TrimSpace(p.APIKeyEnv) != "" {
			key = strings.TrimSpace(os.Getenv(p.APIKeyEnv))
			if key == "" {
				return nil, fmt.Errorf("provider %q: environment %q is empty or unset", p.ID, p.APIKeyEnv)
			}
		}
		if p.Kind == KindVolcengineArk && strings.Contains(key, "|") {
			return nil, fmt.Errorf("provider %q: environment %q looks like a legacy speech console credential (<app_id>|<access_token>), which kind %q does not accept; use the Ark dedicated API Key, or switch the provider to kind %q", p.ID, p.APIKeyEnv, KindVolcengineArk, KindVolcengine)
		}
		idx.Providers[p.ID] = ResolvedProvider{Provider: p, APIKey: key}
	}
	for mid, m := range c.Models {
		if err := c.resolveCapabilities(mid, &m, "models"); err != nil {
			return nil, err
		}
		if err := c.resolveSpeechVoices(mid, &m, "models"); err != nil {
			return nil, err
		}
		if err := c.resolveSpeechParams(mid, &m, "models"); err != nil {
			return nil, err
		}
		if err := normalizeSpeechVoicesDynamic("models", mid, &m); err != nil {
			return nil, err
		}
		nm := normalizeModel(m)
		if err := validateModel(&nm, idx, mid, c.Models, "models"); err != nil {
			return nil, err
		}
		c.Models[mid] = nm
		idx.Models = c.Models
	}
	for mid, m := range c.EmbeddingModels {
		if err := c.resolveCapabilities(mid, &m, "embedding_models"); err != nil {
			return nil, err
		}
		if err := c.resolveSpeechParams(mid, &m, "embedding_models"); err != nil {
			return nil, err
		}
		if err := c.resolveSpeechVoices(mid, &m, "embedding_models"); err != nil {
			return nil, err
		}
		if err := normalizeSpeechVoicesDynamic("embedding_models", mid, &m); err != nil {
			return nil, err
		}
		nm := normalizeModel(m)
		if err := validateModel(&nm, idx, mid, c.EmbeddingModels, "embedding_models"); err != nil {
			return nil, err
		}
		c.EmbeddingModels[mid] = nm
		idx.EmbeddingModels = c.EmbeddingModels
	}
	groups := newQuotaGroups(c.Quotas, c.QuotaOverrides)
	for _, mid := range sortedKeys(c.Models) {
		for _, a := range c.Models[mid].Routing.Accounts {
			groups.add(SectionModels, mid, a)
		}
	}
	for _, mid := range sortedKeys(c.EmbeddingModels) {
		for _, a := range c.EmbeddingModels[mid].Routing.Accounts {
			groups.add(SectionEmbeddingModels, mid, a)
		}
	}
	if err := groups.validate(); err != nil {
		return nil, err
	}
	for _, key := range groups.unreferenced() {
		slog.Warn("config.quota_unreferenced", "quota_key", key)
	}
	idx.Quotas = groups.snapshot()
	idx.QuotaByKey = make(map[string]QuotaGroup, len(idx.Quotas))
	for _, g := range idx.Quotas {
		idx.QuotaByKey[g.Key] = g
	}
	if err := idx.validateQuotaTPM(); err != nil {
		return nil, err
	}
	return idx, nil
}

// validateQuotaTPM rejects a token limit on a row whose endpoint reports no
// token usage. The same rule applies to a limit written on the account entry;
// this covers the limit arriving from a shared quota definition instead, where
// one key can reach rows in several models.
func (idx *Index) validateQuotaTPM() error {
	for _, g := range idx.Quotas {
		if !g.Defined || g.MaxTPM <= 0 {
			continue
		}
		for _, m := range g.Members {
			models := idx.Models
			if m.Section == SectionEmbeddingModels {
				models = idx.EmbeddingModels
			}
			model, ok := models[m.ModelID]
			if !ok {
				continue
			}
			if !modelReportsTokenUsage(m.ModelID, model, idx) {
				return fmt.Errorf("quota %q sets max_tpm, but %s[%q] does not report token usage (only openai_chat, openai_responses and anthropic_messages do); split that row onto its own quota",
					g.Key, m.Section, m.ModelID)
			}
		}
	}
	return nil
}

// referencedProviders lists the provider ids that routed rows actually use.
// The models sections are the activation list: a provider catalog can be shared
// between deployments, and an account nobody here routes to needs no credential
// on this instance.
func (c *Config) referencedProviders() map[string]bool {
	out := map[string]bool{}
	for _, m := range c.Models {
		for _, a := range m.Routing.Accounts {
			out[strings.TrimSpace(a.Provider)] = true
		}
	}
	for _, m := range c.EmbeddingModels {
		for _, a := range m.Routing.Accounts {
			out[strings.TrimSpace(a.Provider)] = true
		}
	}
	return out
}

// normalizeProvider applies per-kind defaults and validates everything that
// does not depend on the environment, so a provider this instance does not use
// is still checked for typos.
func normalizeProvider(p Provider) (Provider, error) {
	if p.ID == "" {
		return p, fmt.Errorf("provider entry missing id")
	}
	if p.Kind == "" {
		return p, fmt.Errorf("provider %q missing kind", p.ID)
	}
	kind := strings.ToLower(p.Kind)
	switch kind {
	case "openai", "anthropic", "google", "google-native", "vertexai", "vertexai-native", ProviderVertexAI, "inworld", "ltx", "minimax", "xai", "elevenlabs", "fish",
		KindVolcengine, KindVolcengineArk:
	default:
		return p, fmt.Errorf("provider %q: unknown kind %q", p.ID, p.Kind)
	}
	p.Kind = kind
	if kind == "inworld" && strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = "https://api.inworld.ai"
	}
	if kind == "ltx" && strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = "https://api.ltx.video/v1"
	}
	if kind == "minimax" && strings.TrimSpace(p.BaseURL) == "" {
		return p, fmt.Errorf("provider %q: minimax kind requires base_url", p.ID)
	}
	if kind == "xai" && strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = "https://api.x.ai/v1"
	}
	if kind == "elevenlabs" && strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = "https://api.elevenlabs.io"
	}
	if kind == "fish" && strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = "https://api.fish.audio"
	}
	if IsVolcengineKind(kind) && strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = VolcengineDefaultBaseURL
	}
	em := strings.ToLower(strings.TrimSpace(p.EndpointMode))
	if em == "" {
		em = "openai"
	}
	switch em {
	case "openai":
	case "configured":
		if p.Kind != "openai" {
			return p, fmt.Errorf("provider %q: endpoint_mode %q is only supported for kind openai", p.ID, em)
		}
	default:
		return p, fmt.Errorf("provider %q: unknown endpoint_mode %q (want openai or configured)", p.ID, p.EndpointMode)
	}
	p.EndpointMode = em
	ah := strings.ToLower(strings.TrimSpace(p.AuthHeader))
	if ah == "" {
		switch kind {
		case "inworld":
			ah = "basic"
		case "anthropic":
			ah = "x-api-key"
		case "elevenlabs":
			ah = "xi-api-key"
		default:
			ah = "bearer"
		}
	}
	switch ah {
	case "bearer", "api-key", "basic", "x-api-key", "xi-api-key":
	default:
		return p, fmt.Errorf("provider %q: unknown auth_header %q (want bearer, api-key, basic, x-api-key, or xi-api-key)", p.ID, p.AuthHeader)
	}
	p.AuthHeader = ah
	if p.APIKeyEnv == "" && p.Kind != "minimax" {
		return p, fmt.Errorf("provider %q missing api_key_env", p.ID)
	}
	if p.Kind == "vertexai" && p.ProjectID == "" && p.BaseURL == "" {
		return p, fmt.Errorf("provider %q: vertexai kind requires project_id (or base_url to override the endpoint)", p.ID)
	}
	return p, nil
}

func sortedKeys(m map[string]Model) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c *Config) resolveCapabilities(mid string, m *Model, section string) error {
	prof := strings.TrimSpace(m.CapabilitiesProfile)
	hasInline := len(m.Capabilities) > 0
	if prof != "" && hasInline {
		return fmt.Errorf("%s[%q]: specify either capabilities or capabilities_profile, not both", section, mid)
	}
	if prof == "" {
		return nil
	}
	if c.CapabilityProfiles == nil {
		return fmt.Errorf("%s[%q]: unknown capabilities_profile %q (capability_profiles is empty)", section, mid, prof)
	}
	caps, ok := c.CapabilityProfiles[prof]
	if !ok {
		return fmt.Errorf("%s[%q]: unknown capabilities_profile %q", section, mid, prof)
	}
	if len(caps) == 0 {
		return fmt.Errorf("%s[%q]: capability_profiles[%q] must be non-empty", section, mid, prof)
	}
	m.Capabilities = append([]string(nil), caps...)
	return nil
}

func (c *Config) resolveSpeechVoices(mid string, m *Model, section string) error {
	prof := strings.TrimSpace(m.SpeechVoicesProfile)
	hasInline := len(m.SpeechVoices) > 0
	if prof != "" && hasInline {
		return fmt.Errorf("%s[%q]: specify either speech_voices or speech_voices_profile, not both", section, mid)
	}
	if prof == "" {
		return nil
	}
	if c.SpeechVoiceProfiles == nil {
		return fmt.Errorf("%s[%q]: unknown speech_voices_profile %q (speech_voice_profiles is empty)", section, mid, prof)
	}
	voices, ok := c.SpeechVoiceProfiles[prof]
	if !ok {
		return fmt.Errorf("%s[%q]: unknown speech_voices_profile %q", section, mid, prof)
	}
	if len(voices) == 0 {
		return fmt.Errorf("%s[%q]: speech_voice_profiles[%q] must be non-empty", section, mid, prof)
	}
	m.SpeechVoices = append([]SpeechVoice(nil), voices...)
	return nil
}

func normalizeSpeechVoicesDynamic(section, mid string, m *Model) error {
	if len(m.SpeechVoices) == 0 {
		return nil
	}
	var adapterRows int
	for _, v := range m.SpeechVoices {
		if strings.TrimSpace(v.Adapter) != "" {
			adapterRows++
		}
	}
	if adapterRows == 0 {
		return nil
	}
	if len(m.SpeechVoices) != 1 {
		return fmt.Errorf("%s[%q]: speech_voices with adapter must contain exactly one entry", section, mid)
	}
	v := m.SpeechVoices[0]
	ad := strings.ToLower(strings.TrimSpace(v.Adapter))
	if ad == "" {
		return nil
	}
	if strings.TrimSpace(v.ID) != "" {
		return fmt.Errorf("%s[%q]: speech_voices adapter entry must not set id", section, mid)
	}
	switch ad {
	case "inworld":
	default:
		return fmt.Errorf("%s[%q]: unknown speech_voices adapter %q (support inworld)", section, mid, v.Adapter)
	}
	var langs []string
	for _, l := range v.Languages {
		l = strings.TrimSpace(l)
		if l != "" {
			langs = append(langs, l)
		}
	}
	sort.Strings(langs)
	m.SpeechVoicesAdapter = ad
	m.SpeechVoicesAdapterLanguages = langs
	m.SpeechVoices = nil
	return nil
}

func normalizeModel(m Model) Model {
	st := strings.ToLower(strings.TrimSpace(m.Routing.Strategy))
	if st == "" {
		st = "round_robin"
	}
	m.Routing.Strategy = st
	return m
}

func validateModel(m *Model, idx *Index, mid string, fallbackModels map[string]Model, section string) error {
	if len(m.Routing.Accounts) == 0 {
		return fmt.Errorf("%s[%q]: routing.accounts is empty", section, mid)
	}
	switch m.Routing.Strategy {
	case "round_robin", "weighted", "random", "pin":
	default:
		return fmt.Errorf("%s[%q]: unknown routing.strategy %q", section, mid, m.Routing.Strategy)
	}
	if m.Routing.Strategy == "weighted" {
		for _, a := range m.Routing.Accounts {
			if a.Weight <= 0 {
				return fmt.Errorf("%s[%q]: weighted strategy requires positive weight for provider %q", section, mid, a.Provider)
			}
		}
	}
	for i := range m.Routing.Accounts {
		a := &m.Routing.Accounts[i]
		if k := strings.TrimSpace(a.Kind); k != "" {
			a.Kind = strings.ToLower(k)
		}
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			return fmt.Errorf("%s[%q]: unknown provider %q in routing.accounts", section, mid, a.Provider)
		}
		if err := ValidateAccountAndProviderKinds(section, mid, rp, *a); err != nil {
			return err
		}
		if a.MaxRPM < 0 {
			return fmt.Errorf("%s[%q]: provider %q: max_rpm must be >= 0", section, mid, a.Provider)
		}
		if a.RPMWindow < 0 {
			return fmt.Errorf("%s[%q]: provider %q: rpm_window must be >= 0", section, mid, a.Provider)
		}
		if a.MaxTPM < 0 {
			return fmt.Errorf("%s[%q]: provider %q: max_tpm must be >= 0", section, mid, a.Provider)
		}
		if a.TPMWindow < 0 {
			return fmt.Errorf("%s[%q]: provider %q: tpm_window must be >= 0", section, mid, a.Provider)
		}
		if a.MaxTPM > 0 && !modelReportsTokenUsage(mid, *m, idx) {
			return fmt.Errorf("%s[%q]: provider %q: max_tpm is only valid on models that report token usage (openai_chat, openai_responses, anthropic_messages); this endpoint does not report token usage", section, mid, a.Provider)
		}
		if a.MaxTPM > 0 {
			if a.TPMEstimate.EWMAAlpha < 0 || a.TPMEstimate.EWMAAlpha > 1 {
				return fmt.Errorf("%s[%q]: provider %q: tpm_estimate.ewma_alpha must be in (0,1]", section, mid, a.Provider)
			}
			if a.TPMEstimate.BytesPerToken < 0 {
				return fmt.Errorf("%s[%q]: provider %q: tpm_estimate.bytes_per_token must be >= 0", section, mid, a.Provider)
			}
			if a.TPMEstimate.PenaltyRatio < 0 {
				return fmt.Errorf("%s[%q]: provider %q: tpm_estimate.penalty_ratio must be >= 0", section, mid, a.Provider)
			}
			if a.TPMEstimate.DefaultOutput < 0 {
				return fmt.Errorf("%s[%q]: provider %q: tpm_estimate.default_output must be >= 0", section, mid, a.Provider)
			}
			if a.TPMEstimate.MinSamples < 0 {
				return fmt.Errorf("%s[%q]: provider %q: tpm_estimate.min_samples must be >= 0", section, mid, a.Provider)
			}
		}
		if a.MaxConcurrency < 0 {
			return fmt.Errorf("%s[%q]: provider %q: max_concurrency must be >= 0", section, mid, a.Provider)
		}
		if a.QueueCapacity < 0 {
			return fmt.Errorf("%s[%q]: provider %q: queue_capacity must be >= 0", section, mid, a.Provider)
		}
	}
	if err := validateModelClientAPIs(section, mid, m, idx); err != nil {
		return err
	}
	for _, fid := range m.Fallback {
		if fid == mid {
			return fmt.Errorf("%s[%q]: fallback cannot reference self", section, mid)
		}
		if _, ok := fallbackModels[fid]; !ok {
			return fmt.Errorf("%s[%q]: fallback references unknown model %q", section, mid, fid)
		}
	}
	if err := normalizeAndValidateCapabilities(m, section, mid); err != nil {
		return err
	}
	if err := normalizeInputModalities(m, section, mid); err != nil {
		return err
	}
	if err := normalizeSpeechVoices(section, mid, m); err != nil {
		return err
	}
	if err := validateSpeechParams(section, mid, m); err != nil {
		return err
	}
	if err := validateSpeechParamsRouting(section, mid, m, idx); err != nil {
		return err
	}
	if err := normalizeAndValidateRequestFixups(m, section, mid); err != nil {
		return err
	}
	if err := validateSpeechVoicesAdapterRouting(section, mid, m, idx); err != nil {
		return err
	}
	return nil
}

func normalizeAndValidateRequestFixups(m *Model, section, mid string) error {
	seen := make(map[string]struct{})
	var norm []string
	for _, raw := range m.RequestFixups {
		f := strings.TrimSpace(raw)
		if f == "" {
			continue
		}
		if _, ok := SupportedRequestFixups[f]; !ok {
			return fmt.Errorf("%s[%q]: unknown request_fixups value %q", section, mid, raw)
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		norm = append(norm, f)
	}
	sort.Strings(norm)
	m.RequestFixups = norm
	return nil
}

func normalizeInputModalities(m *Model, section, mid string) error {
	seen := make(map[string]struct{})
	var norm []string
	for _, raw := range m.InputModalities {
		mod := strings.ToLower(strings.TrimSpace(raw))
		if mod == "" {
			continue
		}
		if mod != "text" && mod != "image" && mod != "audio" && mod != "video" {
			return fmt.Errorf("%s[%q]: invalid input_modalities value %q (want text, image, audio, or video)", section, mid, raw)
		}
		if _, ok := seen[mod]; ok {
			continue
		}
		seen[mod] = struct{}{}
		norm = append(norm, mod)
	}
	sort.Strings(norm)
	m.InputModalities = norm
	return nil
}

func normalizeSpeechVoices(section, mid string, m *Model) error {
	if len(m.SpeechVoices) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	for i := range m.SpeechVoices {
		v := &m.SpeechVoices[i]
		v.ID = strings.TrimSpace(v.ID)
		if v.ID == "" {
			return fmt.Errorf("%s[%q]: speech_voices[%d]: id is required", section, mid, i)
		}
		if _, ok := seen[v.ID]; ok {
			return fmt.Errorf("%s[%q]: speech_voices: duplicate id %q", section, mid, v.ID)
		}
		seen[v.ID] = struct{}{}
		v.Name = strings.TrimSpace(v.Name)
		if v.Name == "" {
			v.Name = v.ID
		}
		v.Description = strings.TrimSpace(v.Description)
		v.Group = strings.TrimSpace(v.Group)
	}
	return nil
}

func validateSpeechVoicesAdapterRouting(section, mid string, m *Model, idx *Index) error {
	if strings.TrimSpace(m.SpeechVoicesAdapter) == "" {
		return nil
	}
	if _, ok := FirstInworldProvider(*m, idx); !ok {
		return fmt.Errorf("%s[%q]: speech_voices adapter %q requires routing.accounts with an effective kind inworld provider", section, mid, m.SpeechVoicesAdapter)
	}
	return nil
}

// FirstInworldProvider returns the resolved provider for the first routing.accounts entry whose effective kind is inworld.
func FirstInworldProvider(m Model, idx *Index) (ResolvedProvider, bool) {
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		if EffectiveKind(rp.Provider, a) == "inworld" {
			return rp, true
		}
	}
	return ResolvedProvider{}, false
}

func normalizeAndValidateCapabilities(m *Model, section, mid string) error {
	seen := make(map[string]struct{})
	var norm []string
	for _, c := range m.Capabilities {
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "" {
			continue
		}
		if c != "chat" && c != "realtime" && c != "image" && c != "video" && c != "audio" && c != "ocr" && c != "embedding" {
			return fmt.Errorf("%s[%q]: invalid capabilities value %q (want chat, realtime, image, video, audio, ocr, or embedding)", section, mid, c)
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		norm = append(norm, c)
	}
	if len(norm) == 0 {
		return fmt.Errorf("%s[%q]: capabilities required (set capabilities or capabilities_profile)", section, mid)
	}
	sort.Strings(norm)
	m.Capabilities = norm

	if section == "embedding_models" {
		var hasEmb bool
		for _, c := range m.Capabilities {
			if c == "embedding" {
				hasEmb = true
				break
			}
		}
		if !hasEmb {
			return fmt.Errorf("%s[%q]: must include capability \"embedding\"", section, mid)
		}
	}
	return nil
}

// Index holds validated config with resolved API keys.
type Index struct {
	Providers       map[string]ResolvedProvider
	Models          map[string]Model
	EmbeddingModels map[string]Model
	Catalog         Catalog
	// ProviderWorkspaces are resolved voice provider workspaces keyed by id.
	ProviderWorkspaces map[string]ResolvedProviderWorkspace
	// ProviderWorkspaceOrder preserves config declaration order for deterministic selection.
	ProviderWorkspaceOrder []string
	// Quotas lists every rate-limit boundary and the routing rows that draw on
	// it, in first-seen order.
	Quotas []QuotaGroup
	// QuotaByKey indexes Quotas so the router can look up the effective limits
	// for a row's key.
	QuotaByKey map[string]QuotaGroup
}

// QuotaGroup is one rate-limit boundary, the routing rows sharing it, and the
// limits that apply after the shared definition and this instance's overrides
// are merged.
type QuotaGroup struct {
	Key string
	// Explicit is true when the rows named this key rather than falling back to
	// a boundary of their own.
	Explicit bool
	// Defined is true when a quotas{} entry backs the key. An explicit key with
	// no definition is a plain grouping label: the limits still come from the
	// account entries, which must then agree.
	Defined bool
	Note    string
	Members []QuotaGroupMember

	MaxRPM         int
	RPMWindow      time.Duration
	MaxTPM         int64
	TPMWindow      time.Duration
	MaxConcurrency int
	QueueCapacity  int
}

// QuotaGroupMember is one routing row inside a quota group.
type QuotaGroupMember struct {
	Section  string
	ModelID  string
	Provider string
	Kind     string
}
