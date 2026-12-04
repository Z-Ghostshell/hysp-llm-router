package accounts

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

var (
	ErrNotFound      = errors.New("not found")
	ErrAccountExists = errors.New("account already exists")
)

const createTablesSQL = `
CREATE TABLE IF NOT EXISTS llm_accounts (
  id TEXT PRIMARY KEY,
  admin_key_hash TEXT UNIQUE NOT NULL,
  admin_key_prefix TEXT NOT NULL,
  model_allowlist JSONB,
  limits JSONB,
  disabled BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS llm_api_keys (
  id BIGSERIAL PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES llm_accounts(id),
  key_hash TEXT UNIQUE NOT NULL,
  key_prefix TEXT NOT NULL,
  label TEXT,
  model_allowlist JSONB,
  limits JSONB,
  disabled BOOLEAN NOT NULL DEFAULT FALSE,
  expires_at TIMESTAMPTZ,
  last_used_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  revoked_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_llm_api_keys_account ON llm_api_keys (account_id);
ALTER TABLE llm_accounts ADD COLUMN IF NOT EXISTS admin_key_suffix TEXT;
ALTER TABLE llm_accounts ADD COLUMN IF NOT EXISTS admin_key_plaintext TEXT;
ALTER TABLE llm_api_keys ADD COLUMN IF NOT EXISTS key_suffix TEXT;
ALTER TABLE llm_api_keys ADD COLUMN IF NOT EXISTS key_plaintext TEXT;
`

// Account is a tenant with one admin key.
type Account struct {
	ID                string    `json:"id"`
	AdminKeyHash      string    `json:"-"`
	AdminKeyPrefix    string    `json:"admin_key_prefix"`
	AdminKeySuffix    *string   `json:"admin_key_suffix,omitempty"`
	AdminKeyPlaintext *string   `json:"admin_key_plaintext,omitempty"`
	ModelAllowlist    []string  `json:"model_allowlist,omitempty"`
	Limits            *Limits   `json:"limits,omitempty"`
	Disabled          bool      `json:"disabled"`
	CreatedAt         time.Time `json:"created_at"`
}

// APIKey is a service key under an account.
type APIKey struct {
	ID             int64      `json:"id"`
	AccountID      string     `json:"account_id"`
	KeyHash        string     `json:"-"`
	KeyPrefix      string     `json:"key_prefix"`
	KeySuffix      *string    `json:"key_suffix,omitempty"`
	KeyPlaintext   *string    `json:"key_plaintext,omitempty"`
	Label          string     `json:"label,omitempty"`
	ModelAllowlist []string   `json:"model_allowlist,omitempty"`
	Limits         *Limits    `json:"limits,omitempty"`
	Disabled       bool       `json:"disabled"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
}

// ServiceKeyInfo is resolved metadata for a business key lookup.
type ServiceKeyInfo struct {
	KeyID            int64
	AccountID        string
	Disabled         bool
	ExpiresAt        *time.Time
	AccountAllowlist []string
	KeyAllowlist     []string
	Limits           Limits
}

// AdminKeyInfo is resolved metadata for an account admin key lookup.
type AdminKeyInfo struct {
	AccountID      string
	Disabled       bool
	ModelAllowlist []string
	Limits         *Limits
}

// Store persists accounts and API keys in Postgres.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore runs migrations and returns a Store using an existing pool.
func NewStore(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, fmt.Errorf("accounts store: nil pool")
	}
	if _, err := pool.Exec(ctx, createTablesSQL); err != nil {
		return nil, fmt.Errorf("accounts create tables: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Pool returns the underlying connection pool.
func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

// CreateAccount inserts a new account with a generated admin key.
// When secure is false (default), the admin key plaintext is stored for later retrieval.
func (s *Store) CreateAccount(ctx context.Context, id string, allowlist []string, limits *Limits, secure bool) (account Account, adminPlaintext string, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Account{}, "", fmt.Errorf("account id is required")
	}
	adminPlaintext, hash, prefix, suffix, err := GenerateKey(KeyKindAdmin)
	if err != nil {
		return Account{}, "", err
	}
	allowJSON, err := marshalJSON(allowlist)
	if err != nil {
		return Account{}, "", err
	}
	limitsJSON, err := marshalLimits(limits)
	if err != nil {
		return Account{}, "", err
	}
	var plaintextPtr *string
	if !secure {
		plaintextPtr = &adminPlaintext
	}
	now := time.Now().UTC()
	_, err = s.pool.Exec(ctx, `
INSERT INTO llm_accounts (id, admin_key_hash, admin_key_prefix, admin_key_suffix, admin_key_plaintext, model_allowlist, limits, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id, hash, prefix, suffix, plaintextPtr, allowJSON, limitsJSON, now)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return Account{}, "", ErrAccountExists
		}
		return Account{}, "", err
	}
	account = Account{
		ID:                id,
		AdminKeyHash:      hash,
		AdminKeyPrefix:    prefix,
		AdminKeySuffix:    &suffix,
		AdminKeyPlaintext: plaintextPtr,
		ModelAllowlist:    allowlist,
		Limits:            limits,
		CreatedAt:         now,
	}
	return account, adminPlaintext, nil
}

// ListAccounts returns all accounts (without admin key hash).
func (s *Store) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, admin_key_prefix, admin_key_suffix, admin_key_plaintext, model_allowlist, limits, disabled, created_at
FROM llm_accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var allowJSON, limitsJSON []byte
		if err := rows.Scan(&a.ID, &a.AdminKeyPrefix, &a.AdminKeySuffix, &a.AdminKeyPlaintext, &allowJSON, &limitsJSON, &a.Disabled, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.ModelAllowlist = allowlistFromJSON(allowJSON)
		a.Limits = limitsFromJSON(limitsJSON)
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAccount returns one account by id.
func (s *Store) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	var allowJSON, limitsJSON []byte
	err := s.pool.QueryRow(ctx, `
SELECT id, admin_key_prefix, admin_key_suffix, admin_key_plaintext, model_allowlist, limits, disabled, created_at
FROM llm_accounts WHERE id = $1`, id).Scan(
		&a.ID, &a.AdminKeyPrefix, &a.AdminKeySuffix, &a.AdminKeyPlaintext, &allowJSON, &limitsJSON, &a.Disabled, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	a.ModelAllowlist = allowlistFromJSON(allowJSON)
	a.Limits = limitsFromJSON(limitsJSON)
	return a, nil
}

// UpdateAccount patches allowlist, limits, and/or disabled.
func (s *Store) UpdateAccount(ctx context.Context, id string, allowlist *[]string, limits *Limits, disabled *bool) (Account, error) {
	cur, err := s.GetAccount(ctx, id)
	if err != nil {
		return Account{}, err
	}
	if allowlist != nil {
		cur.ModelAllowlist = *allowlist
	}
	if limits != nil {
		cur.Limits = limits
	}
	if disabled != nil {
		cur.Disabled = *disabled
	}
	allowJSON, err := marshalJSON(cur.ModelAllowlist)
	if err != nil {
		return Account{}, err
	}
	limitsJSON, err := marshalLimits(cur.Limits)
	if err != nil {
		return Account{}, err
	}
	_, err = s.pool.Exec(ctx, `
UPDATE llm_accounts SET model_allowlist = $2, limits = $3, disabled = $4 WHERE id = $1`,
		id, allowJSON, limitsJSON, cur.Disabled)
	if err != nil {
		return Account{}, err
	}
	return cur, nil
}

// RotateAdminKey replaces the account admin key and returns the new plaintext once.
// When secure is true, the new key plaintext is not stored (shown once in the response only).
func (s *Store) RotateAdminKey(ctx context.Context, id string, secure bool) (plaintext string, hash string, err error) {
	if _, err := s.GetAccount(ctx, id); err != nil {
		return "", "", err
	}
	plaintext, hash, prefix, suffix, err := GenerateKey(KeyKindAdmin)
	if err != nil {
		return "", "", err
	}
	var plaintextPtr *string
	if !secure {
		plaintextPtr = &plaintext
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE llm_accounts SET admin_key_hash = $2, admin_key_prefix = $3, admin_key_suffix = $4, admin_key_plaintext = $5 WHERE id = $1`,
		id, hash, prefix, suffix, plaintextPtr)
	if err != nil {
		return "", "", err
	}
	if tag.RowsAffected() == 0 {
		return "", "", ErrNotFound
	}
	return plaintext, hash, nil
}

// DeleteAccount removes an account and all of its service keys. Usage history rows are retained.
func (s *Store) DeleteAccount(ctx context.Context, id string) (adminKeyHash string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT admin_key_hash FROM llm_accounts WHERE id = $1`, id).Scan(&adminKeyHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM llm_api_keys WHERE account_id = $1`, id); err != nil {
		return "", err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM llm_accounts WHERE id = $1`, id)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return adminKeyHash, nil
}

// LookupServiceKeyByHash loads a service key and its account for auth.
func (s *Store) LookupServiceKeyByHash(ctx context.Context, hash string) (*ServiceKeyInfo, error) {
	var info ServiceKeyInfo
	var keyAllow, acctAllow []byte
	var keyLimits, acctLimits []byte
	var expiresAt *time.Time
	var acctDisabled bool
	err := s.pool.QueryRow(ctx, `
SELECT k.id, k.account_id, k.disabled, k.expires_at, k.model_allowlist, k.limits,
       a.disabled, a.model_allowlist, a.limits
FROM llm_api_keys k
JOIN llm_accounts a ON a.id = k.account_id
WHERE k.key_hash = $1 AND k.revoked_at IS NULL`, hash).Scan(
		&info.KeyID, &info.AccountID, &info.Disabled, &expiresAt, &keyAllow, &keyLimits,
		&acctDisabled, &acctAllow, &acctLimits)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if acctDisabled {
		info.Disabled = true
	}
	info.ExpiresAt = expiresAt
	keyList := allowlistFromJSON(keyAllow)
	acctList := allowlistFromJSON(acctAllow)
	info.AccountAllowlist = acctList
	info.KeyAllowlist = keyList
	kl := limitsFromJSON(keyLimits)
	al := limitsFromJSON(acctLimits)
	info.Limits = Merge(al, kl)
	return &info, nil
}

// LookupAdminKeyByHash loads account for an admin key hash.
func (s *Store) LookupAdminKeyByHash(ctx context.Context, hash string) (*AdminKeyInfo, error) {
	var info AdminKeyInfo
	var allowJSON, limitsJSON []byte
	err := s.pool.QueryRow(ctx, `
SELECT id, disabled, model_allowlist, limits FROM llm_accounts WHERE admin_key_hash = $1`, hash).Scan(
		&info.AccountID, &info.Disabled, &allowJSON, &limitsJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	info.ModelAllowlist = allowlistFromJSON(allowJSON)
	info.Limits = limitsFromJSON(limitsJSON)
	return &info, nil
}

// CreateServiceKey inserts a new business key for an account.
// When secure is false (default), the key plaintext is stored for later retrieval.
func (s *Store) CreateServiceKey(ctx context.Context, accountID, label string, allowlist []string, limits *Limits, expiresAt *time.Time, secure bool) (APIKey, string, error) {
	if _, err := s.GetAccount(ctx, accountID); err != nil {
		return APIKey{}, "", err
	}
	plaintext, hash, prefix, suffix, err := GenerateKey(KeyKindService)
	if err != nil {
		return APIKey{}, "", err
	}
	allowJSON, err := marshalJSON(allowlist)
	if err != nil {
		return APIKey{}, "", err
	}
	limitsJSON, err := marshalLimits(limits)
	if err != nil {
		return APIKey{}, "", err
	}
	var plaintextPtr *string
	if !secure {
		plaintextPtr = &plaintext
	}
	var id int64
	now := time.Now().UTC()
	err = s.pool.QueryRow(ctx, `
INSERT INTO llm_api_keys (account_id, key_hash, key_prefix, key_suffix, key_plaintext, label, model_allowlist, limits, expires_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		accountID, hash, prefix, suffix, plaintextPtr, strings.TrimSpace(label), allowJSON, limitsJSON, expiresAt, now).Scan(&id)
	if err != nil {
		return APIKey{}, "", err
	}
	return APIKey{
		ID:             id,
		AccountID:      accountID,
		KeyHash:        hash,
		KeyPrefix:      prefix,
		KeySuffix:      &suffix,
		KeyPlaintext:   plaintextPtr,
		Label:          label,
		ModelAllowlist: allowlist,
		Limits:         limits,
		ExpiresAt:      expiresAt,
		CreatedAt:      now,
	}, plaintext, nil
}

// ListAllServiceKeys lists service key metadata for every account (no hashes or plaintext).
func (s *Store) ListAllServiceKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, account_id, key_prefix, key_suffix, label, disabled, last_used_at, created_at, revoked_at
FROM llm_api_keys
ORDER BY account_id, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(&k.ID, &k.AccountID, &k.KeyPrefix, &k.KeySuffix, &k.Label,
			&k.Disabled, &k.LastUsedAt, &k.CreatedAt, &k.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ListServiceKeys lists keys for an account (no hashes).
func (s *Store) ListServiceKeys(ctx context.Context, accountID string) ([]APIKey, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, account_id, key_prefix, key_suffix, key_plaintext, label, model_allowlist, limits, disabled, expires_at, last_used_at, created_at, revoked_at
FROM llm_api_keys WHERE account_id = $1 ORDER BY id DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		var k APIKey
		var allowJSON, limitsJSON []byte
		if err := rows.Scan(&k.ID, &k.AccountID, &k.KeyPrefix, &k.KeySuffix, &k.KeyPlaintext, &k.Label, &allowJSON, &limitsJSON,
			&k.Disabled, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedAt, &k.RevokedAt); err != nil {
			return nil, err
		}
		k.ModelAllowlist = allowlistFromJSON(allowJSON)
		k.Limits = limitsFromJSON(limitsJSON)
		out = append(out, k)
	}
	return out, rows.Err()
}

// UpdateServiceKey patches label and/or model_allowlist for an active service key.
func (s *Store) UpdateServiceKey(ctx context.Context, accountID string, keyID int64, label *string, allowlist *[]string) (APIKey, string, error) {
	if label == nil && allowlist == nil {
		return APIKey{}, "", fmt.Errorf("no fields to update")
	}
	var nextLabel *string
	if label != nil {
		trimmed := strings.TrimSpace(*label)
		if trimmed == "" {
			return APIKey{}, "", fmt.Errorf("label is required")
		}
		nextLabel = &trimmed
	}

	var cur APIKey
	var keyHash string
	var allowJSON, limitsJSON []byte
	err := s.pool.QueryRow(ctx, `
SELECT id, account_id, key_hash, key_prefix, key_suffix, key_plaintext, label, model_allowlist, limits,
       disabled, expires_at, last_used_at, created_at, revoked_at
FROM llm_api_keys
WHERE id = $1 AND account_id = $2 AND revoked_at IS NULL`, keyID, accountID).Scan(
		&cur.ID, &cur.AccountID, &keyHash, &cur.KeyPrefix, &cur.KeySuffix, &cur.KeyPlaintext, &cur.Label, &allowJSON, &limitsJSON,
		&cur.Disabled, &cur.ExpiresAt, &cur.LastUsedAt, &cur.CreatedAt, &cur.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return APIKey{}, "", ErrNotFound
	}
	if err != nil {
		return APIKey{}, "", err
	}
	cur.ModelAllowlist = allowlistFromJSON(allowJSON)
	cur.Limits = limitsFromJSON(limitsJSON)
	cur.KeyHash = keyHash

	if allowlist != nil {
		cur.ModelAllowlist = *allowlist
	}
	if nextLabel != nil {
		cur.Label = *nextLabel
	}

	newAllowJSON, err := marshalJSON(cur.ModelAllowlist)
	if err != nil {
		return APIKey{}, "", err
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE llm_api_keys SET label = $3, model_allowlist = $4
WHERE id = $1 AND account_id = $2 AND revoked_at IS NULL`,
		keyID, accountID, cur.Label, newAllowJSON)
	if err != nil {
		return APIKey{}, "", err
	}
	if tag.RowsAffected() == 0 {
		return APIKey{}, "", ErrNotFound
	}
	return cur, keyHash, nil
}

// RevokeServiceKey soft-revokes a key belonging to accountID.
func (s *Store) RevokeServiceKey(ctx context.Context, accountID string, keyID int64) error {
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `
UPDATE llm_api_keys SET revoked_at = $3, disabled = TRUE WHERE id = $1 AND account_id = $2 AND revoked_at IS NULL`,
		keyID, accountID, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchServiceKeyLastUsed updates last_used_at (throttled by caller).
func (s *Store) TouchServiceKeyLastUsed(ctx context.Context, keyID int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE llm_api_keys SET last_used_at = $2 WHERE id = $1`, keyID, at)
	return err
}

// SumAccountTokensToday returns total tokens used today UTC for an account.
func (s *Store) SumAccountTokensToday(ctx context.Context, accountID string) (int64, error) {
	start := time.Now().UTC().Truncate(24 * time.Hour)
	var sum *int64
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(SUM(total_tokens), 0)::bigint FROM llm_usage_records
WHERE account_id = $1 AND created_at >= $2 AND success = TRUE`, accountID, start).Scan(&sum)
	if err != nil {
		return 0, err
	}
	if sum == nil {
		return 0, nil
	}
	return *sum, nil
}

func marshalJSON(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	switch t := v.(type) {
	case []string:
		if len(t) == 0 {
			return nil, nil
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func marshalLimits(l *Limits) ([]byte, error) {
	if l == nil {
		return nil, nil
	}
	return json.Marshal(l)
}
