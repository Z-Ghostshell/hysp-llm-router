package voices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const createTablesSQL = `
CREATE TABLE IF NOT EXISTS llm_voices (
  id TEXT PRIMARY KEY,
  owner_account_id TEXT NOT NULL,
  sub_owner TEXT NOT NULL DEFAULT '',
  visibility TEXT NOT NULL DEFAULT 'private',
  origin TEXT NOT NULL DEFAULT 'clone',
  status TEXT NOT NULL DEFAULT 'active',
  vendor TEXT NOT NULL,
  provider_workspace_id TEXT NOT NULL DEFAULT '',
  vendor_voice_id TEXT NOT NULL,
  display_name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  tags JSONB,
  gender TEXT NOT NULL DEFAULT '',
  age TEXT NOT NULL DEFAULT '',
  accent TEXT NOT NULL DEFAULT '',
  languages JSONB,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_llm_voices_owner ON llm_voices (owner_account_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_llm_voices_visibility ON llm_voices (visibility) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_llm_voices_vendor_binding
  ON llm_voices (vendor, provider_workspace_id, vendor_voice_id) WHERE deleted_at IS NULL;
`

// Store persists voices in Postgres.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore runs migrations and returns a Store using an existing pool.
func NewStore(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, fmt.Errorf("voices store: nil pool")
	}
	if _, err := pool.Exec(ctx, createTablesSQL); err != nil {
		return nil, fmt.Errorf("voices create tables: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Create inserts a new voice row.
func (s *Store) Create(ctx context.Context, p CreateParams) (Voice, error) {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return Voice{}, fmt.Errorf("voice id is required")
	}
	if strings.TrimSpace(p.OwnerAccountID) == "" {
		return Voice{}, fmt.Errorf("owner_account_id is required")
	}
	if strings.TrimSpace(p.Vendor) == "" {
		return Voice{}, fmt.Errorf("vendor is required")
	}
	if strings.TrimSpace(p.VendorVoiceID) == "" {
		return Voice{}, fmt.Errorf("vendor_voice_id is required")
	}
	visibility := NormalizeVisibility(p.Visibility)
	origin := strings.TrimSpace(p.Origin)
	if origin == "" {
		origin = OriginClone
	}
	status := strings.TrimSpace(p.Status)
	if status == "" {
		status = StatusActive
	}
	tagsJSON, err := marshalStrings(p.Tags)
	if err != nil {
		return Voice{}, err
	}
	langsJSON, err := marshalStrings(p.Languages)
	if err != nil {
		return Voice{}, err
	}
	now := time.Now().UTC()
	_, err = s.pool.Exec(ctx, `
INSERT INTO llm_voices
  (id, owner_account_id, sub_owner, visibility, origin, status, vendor, provider_workspace_id, vendor_voice_id,
   display_name, description, tags, gender, age, accent, languages, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$17)`,
		id, p.OwnerAccountID, p.SubOwner, visibility, origin, status, p.Vendor, p.ProviderWorkspaceID, p.VendorVoiceID,
		p.DisplayName, p.Description, tagsJSON, p.Gender, p.Age, p.Accent, langsJSON, now)
	if err != nil {
		return Voice{}, err
	}
	return Voice{
		ID:                  id,
		OwnerAccountID:      p.OwnerAccountID,
		SubOwner:            p.SubOwner,
		Visibility:          visibility,
		Origin:              origin,
		Status:              status,
		Vendor:              p.Vendor,
		ProviderWorkspaceID: p.ProviderWorkspaceID,
		VendorVoiceID:       p.VendorVoiceID,
		DisplayName:         p.DisplayName,
		Description:         p.Description,
		Tags:                p.Tags,
		Gender:              p.Gender,
		Age:                 p.Age,
		Accent:              p.Accent,
		Languages:           p.Languages,
		CreatedAt:           now,
		UpdatedAt:           now,
	}, nil
}

const voiceColumns = `id, owner_account_id, sub_owner, visibility, origin, status, vendor,
  provider_workspace_id, vendor_voice_id, display_name, description, tags, gender, age, accent, languages, created_at, updated_at`

func scanVoice(row pgx.Row) (Voice, error) {
	var v Voice
	var tagsJSON, langsJSON []byte
	err := row.Scan(&v.ID, &v.OwnerAccountID, &v.SubOwner, &v.Visibility, &v.Origin, &v.Status, &v.Vendor,
		&v.ProviderWorkspaceID, &v.VendorVoiceID, &v.DisplayName, &v.Description, &tagsJSON, &v.Gender, &v.Age, &v.Accent, &langsJSON,
		&v.CreatedAt, &v.UpdatedAt)
	if err != nil {
		return Voice{}, err
	}
	v.Tags = stringsFromJSON(tagsJSON)
	v.Languages = stringsFromJSON(langsJSON)
	return v, nil
}

// Get returns one active voice by id.
func (s *Store) Get(ctx context.Context, id string) (Voice, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+voiceColumns+` FROM llm_voices WHERE id = $1 AND deleted_at IS NULL`, id)
	v, err := scanVoice(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Voice{}, ErrNotFound
	}
	if err != nil {
		return Voice{}, err
	}
	return v, nil
}

// List returns voices visible to the caller described by the filter, newest first.
//
// Visibility rules:
//   - global voices are always included (from any account).
//   - account voices are included when owned by the caller's account.
//   - private voices are included when owned by the caller's account AND
//     (the filter has no sub_owner, or the voice's sub_owner matches).
func (s *Store) List(ctx context.Context, f ListFilter) ([]Voice, error) {
	var (
		args   []any
		where  []string
		nextID = func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	)
	where = append(where, "deleted_at IS NULL")
	if strings.TrimSpace(f.Vendor) != "" {
		where = append(where, "vendor = "+nextID(strings.ToLower(strings.TrimSpace(f.Vendor))))
	}

	acct := strings.TrimSpace(f.AccountID)
	sub := strings.TrimSpace(f.SubOwner)

	// Build the visibility predicate as an OR of allowed cases.
	var vis []string
	if f.IncludeGlobal {
		vis = append(vis, "visibility = '"+VisibilityGlobal+"'")
	}
	if acct != "" {
		acctPlaceholder := nextID(acct)
		vis = append(vis, "(visibility = '"+VisibilityAccount+"' AND owner_account_id = "+acctPlaceholder+")")
		if sub != "" {
			subPlaceholder := nextID(sub)
			vis = append(vis, "(visibility = '"+VisibilityPrivate+"' AND owner_account_id = "+acctPlaceholder+" AND sub_owner = "+subPlaceholder+")")
		} else {
			vis = append(vis, "(visibility = '"+VisibilityPrivate+"' AND owner_account_id = "+acctPlaceholder+")")
		}
	}
	if len(vis) == 0 {
		// No account and not including global: nothing is visible.
		return nil, nil
	}
	where = append(where, "("+strings.Join(vis, " OR ")+")")

	q := `SELECT ` + voiceColumns + ` FROM llm_voices WHERE ` + strings.Join(where, " AND ") + ` ORDER BY created_at DESC, id`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Voice
	for rows.Next() {
		v, err := scanVoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Update patches mutable metadata and returns the updated voice.
func (s *Store) Update(ctx context.Context, id string, p UpdateParams) (Voice, error) {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Voice{}, err
	}
	if p.DisplayName != nil {
		cur.DisplayName = *p.DisplayName
	}
	if p.Description != nil {
		cur.Description = *p.Description
	}
	if p.Tags != nil {
		cur.Tags = *p.Tags
	}
	if p.Gender != nil {
		cur.Gender = *p.Gender
	}
	if p.Age != nil {
		cur.Age = *p.Age
	}
	if p.Accent != nil {
		cur.Accent = *p.Accent
	}
	if p.Languages != nil {
		cur.Languages = *p.Languages
	}
	if p.Status != nil {
		cur.Status = *p.Status
	}
	tagsJSON, err := marshalStrings(cur.Tags)
	if err != nil {
		return Voice{}, err
	}
	langsJSON, err := marshalStrings(cur.Languages)
	if err != nil {
		return Voice{}, err
	}
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `
UPDATE llm_voices SET display_name=$2, description=$3, tags=$4, gender=$5, age=$6, accent=$7, languages=$8, status=$9, updated_at=$10
WHERE id=$1 AND deleted_at IS NULL`,
		id, cur.DisplayName, cur.Description, tagsJSON, cur.Gender, cur.Age, cur.Accent, langsJSON, cur.Status, now)
	if err != nil {
		return Voice{}, err
	}
	if tag.RowsAffected() == 0 {
		return Voice{}, ErrNotFound
	}
	cur.UpdatedAt = now
	return cur, nil
}

// SetVisibility updates the visibility level of a voice.
func (s *Store) SetVisibility(ctx context.Context, id, visibility string) (Voice, error) {
	if !ValidVisibility(visibility) {
		return Voice{}, fmt.Errorf("invalid visibility %q", visibility)
	}
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `
UPDATE llm_voices SET visibility=$2, updated_at=$3 WHERE id=$1 AND deleted_at IS NULL`,
		id, NormalizeVisibility(visibility), now)
	if err != nil {
		return Voice{}, err
	}
	if tag.RowsAffected() == 0 {
		return Voice{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// ListByStatus returns active (non-deleted) voices in the given status, up to
// limit. Used by the async reconciler to find voices still training.
func (s *Store) ListByStatus(ctx context.Context, status string, limit int) ([]Voice, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT `+voiceColumns+`
FROM llm_voices WHERE status = $1 AND deleted_at IS NULL ORDER BY updated_at ASC LIMIT $2`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Voice
	for rows.Next() {
		v, err := scanVoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SetStatus updates only the lifecycle status of a voice.
func (s *Store) SetStatus(ctx context.Context, id, status string) error {
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `UPDATE llm_voices SET status=$2, updated_at=$3 WHERE id=$1 AND deleted_at IS NULL`, id, status, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDelete marks a voice deleted (retains the row and its vendor binding history).
func (s *Store) SoftDelete(ctx context.Context, id string) error {
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `UPDATE llm_voices SET deleted_at=$2, updated_at=$2 WHERE id=$1 AND deleted_at IS NULL`, id, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func marshalStrings(v []string) ([]byte, error) {
	if len(v) == 0 {
		return nil, nil
	}
	return json.Marshal(v)
}

func stringsFromJSON(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}
