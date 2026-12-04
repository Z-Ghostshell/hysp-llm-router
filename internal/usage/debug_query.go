package usage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrDebugDisabled is returned when debug capture is not enabled.
var ErrDebugDisabled = errors.New("debug capture disabled")

// DebugQueryFilters scopes debug record queries.
type DebugQueryFilters struct {
	From         time.Time
	To           time.Time
	Endpoint     string
	ProviderID   string
	LogicalModel string
	AccountID    string
	RequestID    string
}

// DebugMetaResult describes debug capture availability and data bounds.
type DebugMetaResult struct {
	Enabled   bool
	Earliest  *time.Time
	Latest    *time.Time
	RowCount  int64
	Providers []string
}

// DebugRecordRow is a list row without raw bodies.
type DebugRecordRow struct {
	ID                int64   `json:"id"`
	RequestID         string  `json:"request_id"`
	CreatedAt         string  `json:"created_at"`
	Endpoint          string  `json:"endpoint"`
	ProviderID        *string `json:"provider_id,omitempty"`
	ProviderKind      *string `json:"provider_kind,omitempty"`
	LogicalModel      *string `json:"logical_model,omitempty"`
	UpstreamModel     *string `json:"upstream_model,omitempty"`
	AccountID         *string `json:"account_id,omitempty"`
	APIKeyID          *int64  `json:"api_key_id,omitempty"`
	Stream            bool    `json:"stream"`
	StatusCode        int     `json:"status_code"`
	Error             *string `json:"error,omitempty"`
	RequestBodyBytes  int     `json:"request_body_bytes"`
	ResponseBodyBytes int     `json:"response_body_bytes"`
	RequestTruncated  bool    `json:"request_truncated"`
	ResponseTruncated bool    `json:"response_truncated"`
}

// DebugRecordsPage is a paginated list of debug rows.
type DebugRecordsPage struct {
	From    time.Time        `json:"-"`
	To      time.Time        `json:"-"`
	Total   int64            `json:"total"`
	Limit   int              `json:"limit"`
	Offset  int              `json:"offset"`
	Records []DebugRecordRow `json:"records"`
}

// DebugRecordDetail includes base64-encoded raw bodies.
type DebugRecordDetail struct {
	DebugRecordRow
	RequestBody  string `json:"request_body,omitempty"`
	ResponseBody string `json:"response_body,omitempty"`
}

// ParseDebugEndpointFilter validates an optional endpoint filter for debug queries.
func ParseDebugEndpointFilter(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	switch Endpoint(s) {
	case EndpointChat, EndpointResponses, EndpointMessages,
		EndpointAudioSpeech, EndpointImages, EndpointImagesEdits, EndpointVideos:
		return s, nil
	default:
		return "", fmt.Errorf("invalid endpoint %q", s)
	}
}

func buildDebugWhere(f DebugQueryFilters) (string, []any) {
	var clauses []string
	var args []any
	n := 1
	clauses = append(clauses, fmt.Sprintf("created_at >= $%d", n))
	args = append(args, f.From)
	n++
	clauses = append(clauses, fmt.Sprintf("created_at < $%d", n))
	args = append(args, f.To)
	n++

	if ep := strings.TrimSpace(f.Endpoint); ep != "" {
		clauses = append(clauses, fmt.Sprintf("endpoint = $%d", n))
		args = append(args, ep)
		n++
	}
	if pid := strings.TrimSpace(f.ProviderID); pid != "" {
		clauses = append(clauses, fmt.Sprintf("provider_id = $%d", n))
		args = append(args, pid)
		n++
	}
	if lm := strings.TrimSpace(f.LogicalModel); lm != "" {
		clauses = append(clauses, fmt.Sprintf("logical_model = $%d", n))
		args = append(args, lm)
		n++
	}
	if acct := strings.TrimSpace(f.AccountID); acct != "" {
		clauses = append(clauses, fmt.Sprintf("account_id = $%d", n))
		args = append(args, acct)
		n++
	}
	if rid := strings.TrimSpace(f.RequestID); rid != "" {
		clauses = append(clauses, fmt.Sprintf("request_id = $%d", n))
		args = append(args, rid)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// QueryMeta returns debug capture status and data bounds.
func (r *DebugRecorder) QueryMeta(ctx context.Context) (*DebugMetaResult, error) {
	if r == nil || r.pool == nil {
		return &DebugMetaResult{Enabled: false}, nil
	}
	var out DebugMetaResult
	out.Enabled = true
	row := r.pool.QueryRow(ctx, `
SELECT COUNT(*)::bigint, MIN(created_at), MAX(created_at)
FROM llm_debug_records`)
	var earliest, latest *time.Time
	if err := row.Scan(&out.RowCount, &earliest, &latest); err != nil {
		return nil, err
	}
	out.Earliest = earliest
	out.Latest = latest
	providers, err := r.distinctProviders(ctx)
	if err != nil {
		return nil, err
	}
	out.Providers = providers
	return &out, nil
}

func (r *DebugRecorder) distinctProviders(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
SELECT DISTINCT provider_id
FROM llm_debug_records
WHERE provider_id IS NOT NULL AND provider_id <> ''
ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// QueryRecords returns a paginated list of debug records without raw bodies.
func (r *DebugRecorder) QueryRecords(ctx context.Context, f DebugQueryFilters, limit, offset int) (*DebugRecordsPage, error) {
	if r == nil || r.pool == nil {
		return nil, ErrDebugDisabled
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	where, args := buildDebugWhere(f)
	countSQL := `SELECT COUNT(*)::bigint FROM llm_debug_records` + where
	var total int64
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	listSQL := `
SELECT
  id, request_id, created_at, endpoint,
  provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id, stream, status_code, error,
  COALESCE(octet_length(request_body), 0),
  COALESCE(octet_length(response_body), 0),
  request_truncated, response_truncated
FROM llm_debug_records` + where + `
ORDER BY created_at DESC
LIMIT $` + strconv.Itoa(len(args)+1) + ` OFFSET $` + strconv.Itoa(len(args)+2)

	rows, err := r.pool.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	page := &DebugRecordsPage{
		From:    f.From,
		To:      f.To,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		Records: []DebugRecordRow{},
	}
	for rows.Next() {
		rec, err := scanDebugRecordRow(rows)
		if err != nil {
			return nil, err
		}
		page.Records = append(page.Records, rec)
	}
	return page, rows.Err()
}

// QueryRecordByID returns one debug record with base64-encoded bodies.
func (r *DebugRecorder) QueryRecordByID(ctx context.Context, id int64) (*DebugRecordDetail, error) {
	if r == nil || r.pool == nil {
		return nil, ErrDebugDisabled
	}
	if id <= 0 {
		return nil, fmt.Errorf("invalid id")
	}
	row := r.pool.QueryRow(ctx, `
SELECT
  id, request_id, created_at, endpoint,
  provider_id, provider_kind, logical_model, upstream_model,
  account_id, api_key_id, stream, status_code, error,
  COALESCE(octet_length(request_body), 0),
  COALESCE(octet_length(response_body), 0),
  request_truncated, response_truncated,
  request_body, response_body
FROM llm_debug_records
WHERE id = $1`, id)

	rec, reqBody, respBody, err := scanDebugRecordDetail(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("record not found")
		}
		return nil, err
	}
	if len(reqBody) > 0 {
		rec.RequestBody = base64.StdEncoding.EncodeToString(reqBody)
	}
	if len(respBody) > 0 {
		rec.ResponseBody = base64.StdEncoding.EncodeToString(respBody)
	}
	return rec, nil
}

type debugRowScanner interface {
	Scan(dest ...any) error
}

func scanDebugRecordRow(row debugRowScanner) (DebugRecordRow, error) {
	var (
		rec       DebugRecordRow
		createdAt time.Time
		provider  *string
		kind      *string
		logical   *string
		upstream  *string
		account   *string
		keyID     *int64
		errText   *string
	)
	if err := row.Scan(
		&rec.ID, &rec.RequestID, &createdAt, &rec.Endpoint,
		&provider, &kind, &logical, &upstream,
		&account, &keyID, &rec.Stream, &rec.StatusCode, &errText,
		&rec.RequestBodyBytes, &rec.ResponseBodyBytes,
		&rec.RequestTruncated, &rec.ResponseTruncated,
	); err != nil {
		return DebugRecordRow{}, err
	}
	rec.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	rec.ProviderID = provider
	rec.ProviderKind = kind
	rec.LogicalModel = logical
	rec.UpstreamModel = upstream
	rec.AccountID = account
	rec.APIKeyID = keyID
	rec.Error = errText
	return rec, nil
}

func scanDebugRecordDetail(row debugRowScanner) (*DebugRecordDetail, []byte, []byte, error) {
	var (
		rec       DebugRecordRow
		createdAt time.Time
		provider  *string
		kind      *string
		logical   *string
		upstream  *string
		account   *string
		keyID     *int64
		errText   *string
		reqBody   []byte
		respBody  []byte
	)
	if err := row.Scan(
		&rec.ID, &rec.RequestID, &createdAt, &rec.Endpoint,
		&provider, &kind, &logical, &upstream,
		&account, &keyID, &rec.Stream, &rec.StatusCode, &errText,
		&rec.RequestBodyBytes, &rec.ResponseBodyBytes,
		&rec.RequestTruncated, &rec.ResponseTruncated,
		&reqBody, &respBody,
	); err != nil {
		return nil, nil, nil, err
	}
	rec.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	rec.ProviderID = provider
	rec.ProviderKind = kind
	rec.LogicalModel = logical
	rec.UpstreamModel = upstream
	rec.AccountID = account
	rec.APIKeyID = keyID
	rec.Error = errText
	return &DebugRecordDetail{DebugRecordRow: rec}, reqBody, respBody, nil
}
