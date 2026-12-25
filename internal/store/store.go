// Package store keeps organisations, API keys, connected accounts and posts
// in one SQLite file. Writes are serialised through a single connection;
// no transaction is ever held across a network call.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db *sql.DB
	// Events turns on the webhook outbox. Off, state changes write no events, so an operator
	// without a webhook endpoint does not accumulate rows nobody will send.
	Events bool
}

const schema = `
CREATE TABLE IF NOT EXISTS organizations (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS api_keys (
  hash TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id),
  created_at TEXT NOT NULL, revoked_at TEXT);
CREATE TABLE IF NOT EXISTS connect_sessions (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), platform TEXT NOT NULL,
  lookup TEXT UNIQUE, secret TEXT, created_at TEXT NOT NULL, used_at TEXT);
CREATE TABLE IF NOT EXISTS accounts (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), platform TEXT NOT NULL,
  external_id TEXT NOT NULL, handle TEXT NOT NULL, status TEXT NOT NULL, token TEXT,
  token_expires_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
  UNIQUE (org_id, platform, external_id));
CREATE TABLE IF NOT EXISTS posts (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), account_id TEXT NOT NULL REFERENCES accounts(id),
  platform TEXT NOT NULL, idem_key TEXT, body_hash TEXT NOT NULL, text TEXT NOT NULL, title TEXT,
  scheduled_at TEXT, status TEXT NOT NULL, url TEXT, external_ids TEXT NOT NULL DEFAULT '[]',
  error_code TEXT, error_message TEXT, attempts INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL, published_at TEXT,
  UNIQUE (org_id, idem_key));
CREATE INDEX IF NOT EXISTS posts_due ON posts (status, scheduled_at);
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("migrating: %w", err)
	}
	st := &Store{db: db}
	if err := st.migrate(); err != nil {
		return nil, fmt.Errorf("migrating: %w", err)
	}
	return st, nil
}

// migrate adds what later versions need to a database created by an earlier one. Each step checks
// before it changes anything, so it is safe to run on every start.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(eventsSchema); err != nil {
		return err
	}
	for _, c := range []struct{ table, column, def string }{
		// A LinkedIn refresh token (sealed) and when it stops working; only apps LinkedIn has
		// approved for programmatic refresh receive one.
		{"accounts", "refresh_token", "TEXT"},
		{"accounts", "refresh_expires_at", "TEXT"},
		// The token expiry already reported as social.account.expiring, so it is sent once.
		{"accounts", "expiry_notified_for", "TEXT"},
		// What the key may do. Keys issued before scopes existed could do everything, and still can.
		{"api_keys", "scope", "TEXT NOT NULL DEFAULT 'manage'"},
	} {
		if err := s.addColumn(c.table, c.column, c.def); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) addColumn(table, column, def string) error {
	rows, err := s.db.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = s.db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + def)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseTime(v sql.NullString) *time.Time {
	if !v.Valid || v.String == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, v.String)
	if err != nil {
		return nil
	}
	return &t
}

func ns(v string) sql.NullString { return sql.NullString{String: v, Valid: v != ""} }

// ───────── organisations and keys ─────────

// Scope is what an API key may do. Each level includes the ones before it.
type Scope string

const (
	ScopeRead    Scope = "read"    // see accounts and posts
	ScopePublish Scope = "publish" // and publish, schedule and cancel posts
	ScopeManage  Scope = "manage"  // and connect and disconnect accounts
)

var scopeRank = map[Scope]int{ScopeRead: 1, ScopePublish: 2, ScopeManage: 3}

func (s Scope) Valid() bool { return scopeRank[s] > 0 }

// Allows reports whether a key with this scope may do what need requires. Unknown scopes allow nothing.
func (s Scope) Allows(need Scope) bool {
	return s.Valid() && need.Valid() && scopeRank[s] >= scopeRank[need]
}

// Org is an organisation, as seen through the API key that identified it.
type Org struct {
	ID, Name string
	Scope    Scope
}

// CreateOrgWithKey creates an organisation and returns its first API key (shown once), which may do everything.
func (s *Store) CreateOrgWithKey(ctx context.Context, name string) (Org, string, error) {
	org := Org{ID: RandomID("org_"), Name: name, Scope: ScopeManage}
	key := NewAPIKey()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Org{}, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO organizations (id, name, created_at) VALUES (?, ?, ?)`, org.ID, name, now()); err != nil {
		return Org{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO api_keys (hash, org_id, created_at, scope) VALUES (?, ?, ?, ?)`, HashKey(key), org.ID, now(), org.Scope); err != nil {
		return Org{}, "", err
	}
	return org, key, tx.Commit()
}

func (s *Store) OrgByKey(ctx context.Context, key string) (Org, error) {
	var o Org
	err := s.db.QueryRowContext(ctx, `SELECT o.id, o.name, k.scope FROM api_keys k JOIN organizations o ON o.id = k.org_id
		WHERE k.hash = ? AND k.revoked_at IS NULL`, HashKey(key)).Scan(&o.ID, &o.Name, &o.Scope)
	if errors.Is(err, sql.ErrNoRows) {
		return Org{}, ErrNotFound
	}
	return o, err
}

// ───────── connect sessions ─────────

type ConnectSession struct {
	ID, OrgID, Platform, Secret string
	CreatedAt                   time.Time
	Used                        bool
}

func (s *Store) CreateConnectSession(ctx context.Context, orgID, platform string) (ConnectSession, error) {
	cs := ConnectSession{ID: RandomID("cs_"), OrgID: orgID, Platform: platform, CreatedAt: time.Now().UTC()}
	_, err := s.db.ExecContext(ctx, `INSERT INTO connect_sessions (id, org_id, platform, created_at) VALUES (?, ?, ?, ?)`,
		cs.ID, orgID, platform, cs.CreatedAt.Format(time.RFC3339Nano))
	return cs, err
}

func (s *Store) scanSession(row *sql.Row) (ConnectSession, error) {
	var cs ConnectSession
	var secret, created, used sql.NullString
	err := row.Scan(&cs.ID, &cs.OrgID, &cs.Platform, &secret, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return cs, ErrNotFound
	}
	if err != nil {
		return cs, err
	}
	cs.Secret, cs.Used = secret.String, used.Valid
	if t := parseTime(created); t != nil {
		cs.CreatedAt = *t
	}
	return cs, nil
}

func (s *Store) ConnectSession(ctx context.Context, id string) (ConnectSession, error) {
	return s.scanSession(s.db.QueryRowContext(ctx, `SELECT id, org_id, platform, secret, created_at, used_at FROM connect_sessions WHERE id = ?`, id))
}

func (s *Store) ConnectSessionByLookup(ctx context.Context, lookup string) (ConnectSession, error) {
	return s.scanSession(s.db.QueryRowContext(ctx, `SELECT id, org_id, platform, secret, created_at, used_at FROM connect_sessions WHERE lookup = ?`, lookup))
}

// SetSessionLookup records how the provider callback will identify the session.
func (s *Store) SetSessionLookup(ctx context.Context, id, lookup, sealedSecret string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE connect_sessions SET lookup = ?, secret = ? WHERE id = ? AND used_at IS NULL`, lookup, ns(sealedSecret), id)
	return err
}

// UseSession marks the session consumed; false if it was already used.
func (s *Store) UseSession(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE connect_sessions SET used_at = ?, secret = NULL WHERE id = ? AND used_at IS NULL`, now(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ───────── accounts ─────────

type Account struct {
	ID, OrgID, Platform, ExternalID, Handle, Status, SealedToken string
	TokenExpiresAt                                               *time.Time
	// SealedRefresh is empty unless the platform issued a refresh token.
	SealedRefresh    string
	RefreshExpiresAt *time.Time
}

// Renewable reports whether the access token can be renewed without the member, through t.
func (a Account) Renewable(t time.Time) bool {
	return a.SealedRefresh != "" && (a.RefreshExpiresAt == nil || t.Before(*a.RefreshExpiresAt))
}

const accountCols = `id, org_id, platform, external_id, handle, status, token, token_expires_at, refresh_token, refresh_expires_at`

func scanAccount(sc interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var token, exp, refresh, refreshExp sql.NullString
	if err := sc.Scan(&a.ID, &a.OrgID, &a.Platform, &a.ExternalID, &a.Handle, &a.Status, &token, &exp, &refresh, &refreshExp); err != nil {
		return a, err
	}
	a.SealedToken, a.TokenExpiresAt = token.String, parseTime(exp)
	a.SealedRefresh, a.RefreshExpiresAt = refresh.String, parseTime(refreshExp)
	return a, nil
}

func optTime(t time.Time) sql.NullString {
	if t.IsZero() {
		return sql.NullString{}
	}
	return ns(t.UTC().Format(time.RFC3339Nano))
}

// UpsertAccount stores (or reconnects) an account and returns it.
func (s *Store) UpsertAccount(ctx context.Context, orgID, platform, externalID, handle, sealedToken string, expiresAt time.Time) (Account, error) {
	exp := ""
	if !expiresAt.IsZero() {
		exp = expiresAt.UTC().Format(time.RFC3339Nano)
	}
	t := now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO accounts (id, org_id, platform, external_id, handle, status, token, token_expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?)
		ON CONFLICT (org_id, platform, external_id) DO UPDATE SET handle = excluded.handle, status = 'active',
		token = excluded.token, token_expires_at = excluded.token_expires_at, updated_at = excluded.updated_at,
		refresh_token = NULL, refresh_expires_at = NULL`,
		RandomID("acc_"), orgID, platform, externalID, handle, sealedToken, ns(exp), t, t)
	if err != nil {
		return Account{}, err
	}
	return scanAccount(s.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE org_id = ? AND platform = ? AND external_id = ?`, orgID, platform, externalID))
}

func (s *Store) Account(ctx context.Context, orgID, id string) (Account, error) {
	a, err := scanAccount(s.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE org_id = ? AND id = ?`, orgID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

func (s *Store) Accounts(ctx context.Context, orgID string) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE org_id = ? ORDER BY created_at`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetRefresh records the refresh token a connection came with (sealed), or clears it when sealed is "".
func (s *Store) SetRefresh(ctx context.Context, id, sealedRefresh string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE accounts SET refresh_token = ?, refresh_expires_at = ?, updated_at = ? WHERE id = ?`,
		ns(sealedRefresh), optTime(expiresAt), now(), id)
	return err
}

// RenewToken stores a renewed access token, and the refresh token that came with it. It never
// revives an account that was disconnected meanwhile.
func (s *Store) RenewToken(ctx context.Context, id, sealedToken string, expiresAt time.Time, sealedRefresh string, refreshExpiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE accounts SET token = ?, token_expires_at = ?, refresh_token = ?, refresh_expires_at = ?, updated_at = ?
		WHERE id = ? AND status = 'active'`, sealedToken, optTime(expiresAt), ns(sealedRefresh), optTime(refreshExpiresAt), now(), id)
	return err
}

// AccountsToRenew lists active accounts holding a refresh token whose access token expires before t.
func (s *Store) AccountsToRenew(ctx context.Context, before time.Time) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE status = 'active' AND refresh_token IS NOT NULL
		AND token_expires_at IS NOT NULL AND token_expires_at < ? ORDER BY token_expires_at LIMIT 100`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAccountStatus changes status; "revoked" also wipes the token.
// An active account turning to "error" emits social.account.reconnect_required once. Revoking is
// always asked for by the API caller, which therefore needs no event.
func (s *Store) SetAccountStatus(ctx context.Context, id, status string) error {
	q := `UPDATE accounts SET status = ?, updated_at = ? WHERE id = ? AND status != ?`
	if status == "revoked" {
		q = `UPDATE accounts SET status = ?, updated_at = ?, token = NULL, token_expires_at = NULL, refresh_token = NULL, refresh_expires_at = NULL WHERE id = ? AND status != ?`
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var previous string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM accounts WHERE id = ?`, id).Scan(&previous); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, q, status, now(), id, status); err != nil {
			return err
		}
		if status != "error" || previous != "active" {
			return nil
		}
		a, err := scanAccount(tx.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = ?`, id))
		if err != nil {
			return err
		}
		return s.accountEvent(ctx, tx, a, EventAccountReconnect)
	})
}

// ───────── posts ─────────

type Post struct {
	ID, OrgID, AccountID, Platform, IdemKey, BodyHash, Text, Title string
	ScheduledAt, CreatedAt, PublishedAt                            *time.Time
	Status, URL, ErrorCode, ErrorMessage                           string
	ExternalIDs                                                    []string
	Attempts                                                       int
}

const postCols = `id, org_id, account_id, platform, idem_key, body_hash, text, title, scheduled_at, status, url,
	external_ids, error_code, error_message, attempts, created_at, published_at`

func scanPost(sc interface{ Scan(...any) error }) (Post, error) {
	var p Post
	var idem, title, sched, url, ext, code, msg, created, pub sql.NullString
	if err := sc.Scan(&p.ID, &p.OrgID, &p.AccountID, &p.Platform, &idem, &p.BodyHash, &p.Text, &title, &sched, &p.Status,
		&url, &ext, &code, &msg, &p.Attempts, &created, &pub); err != nil {
		return p, err
	}
	p.IdemKey, p.Title, p.URL, p.ErrorCode, p.ErrorMessage = idem.String, title.String, url.String, code.String, msg.String
	p.ScheduledAt, p.CreatedAt, p.PublishedAt = parseTime(sched), parseTime(created), parseTime(pub)
	_ = json.Unmarshal([]byte(ext.String), &p.ExternalIDs)
	return p, nil
}

// CreatePost inserts a post, or returns the existing one for the same
// idempotency key (existing=true).
func (s *Store) CreatePost(ctx context.Context, p Post) (Post, bool, error) {
	if p.IdemKey != "" {
		if existing, err := s.PostByIdemKey(ctx, p.OrgID, p.IdemKey); err == nil {
			return existing, true, nil
		} else if !errors.Is(err, ErrNotFound) {
			return Post{}, false, err
		}
	}
	p.ID = RandomID("post_")
	sched := ""
	if p.ScheduledAt != nil {
		sched = p.ScheduledAt.UTC().Format(time.RFC3339Nano)
	}
	t := now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO posts (id, org_id, account_id, platform, idem_key, body_hash, text, title, scheduled_at, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.OrgID, p.AccountID, p.Platform, ns(p.IdemKey), p.BodyHash, p.Text, ns(p.Title), ns(sched), p.Status, t, t)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") && p.IdemKey != "" {
		existing, err2 := s.PostByIdemKey(ctx, p.OrgID, p.IdemKey)
		return existing, true, err2
	}
	if err != nil {
		return Post{}, false, err
	}
	created, err := s.Post(ctx, p.OrgID, p.ID)
	return created, false, err
}

func (s *Store) Post(ctx context.Context, orgID, id string) (Post, error) {
	p, err := scanPost(s.db.QueryRowContext(ctx, `SELECT `+postCols+` FROM posts WHERE org_id = ? AND id = ?`, orgID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) PostByIdemKey(ctx context.Context, orgID, key string) (Post, error) {
	p, err := scanPost(s.db.QueryRowContext(ctx, `SELECT `+postCols+` FROM posts WHERE org_id = ? AND idem_key = ?`, orgID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// Claim moves a post to "queued" if it is in one of from; only one caller wins. It returns the row
// as claimed: the caller's own copy may predate another attempt that posted part of a thread. A post
// whose outcome is unknown is never claimed, because it may already be live.
func (s *Store) Claim(ctx context.Context, id string, from ...string) (Post, bool, error) {
	ph := strings.TrimSuffix(strings.Repeat("?,", len(from)), ",")
	args := []any{now(), id}
	for _, f := range from {
		args = append(args, f)
	}
	p, err := scanPost(s.db.QueryRowContext(ctx, `UPDATE posts SET status = 'queued', attempts = attempts + 1, updated_at = ?
		WHERE id = ? AND status IN (`+ph+`) AND COALESCE(error_code, '') != 'outcome_unknown' RETURNING `+postCols, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Post{}, false, nil
	}
	return p, err == nil, err
}

func (s *Store) SetExternalIDs(ctx context.Context, id string, ids []string) error {
	raw, _ := json.Marshal(ids)
	_, err := s.db.ExecContext(ctx, `UPDATE posts SET external_ids = ?, updated_at = ? WHERE id = ?`, string(raw), now(), id)
	return err
}

func (s *Store) MarkPublished(ctx context.Context, id, url string, ids []string) error {
	raw, _ := json.Marshal(ids)
	t := now()
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'published', url = ?, external_ids = ?, error_code = NULL,
		error_message = NULL, published_at = ?, updated_at = ? WHERE id = ?`, ns(url), string(raw), t, t, id); err != nil {
			return err
		}
		return s.postEvent(ctx, tx, id, EventPostPublished)
	})
}

// MarkFailed records a final failure. (A transient failure on a scheduled post is Reschedule.)
func (s *Store) MarkFailed(ctx context.Context, id, code, message string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'failed', error_code = ?, error_message = ?, updated_at = ? WHERE id = ?`,
			code, message, now(), id); err != nil {
			return err
		}
		return s.postEvent(ctx, tx, id, EventPostFailed)
	})
}

// Reschedule puts a post back on the schedule after a transient failure, keeping the reason visible.
func (s *Store) Reschedule(ctx context.Context, id string, at time.Time, code, message string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE posts SET status = 'scheduled', scheduled_at = ?, error_code = ?, error_message = ?, updated_at = ? WHERE id = ?`,
		at.UTC().Format(time.RFC3339Nano), code, message, now(), id)
	return err
}

// DuePosts lists scheduled posts whose time has come.
func (s *Store) DuePosts(ctx context.Context, at time.Time) ([]Post, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+postCols+` FROM posts WHERE status = 'scheduled' AND scheduled_at <= ? ORDER BY scheduled_at LIMIT 50`,
		at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecoverStuck closes posts left "queued" by a crash. The request may have reached the provider,
// so none of them is republished automatically, scheduled ones included: a person checks the
// account and decides. Posts whose outcome is known never stay queued.
func (s *Store) RecoverStuck(ctx context.Context, olderThan time.Duration) (int64, error) {
	cutoff := time.Now().UTC().Add(-olderThan).Format(time.RFC3339Nano)
	var n int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM posts WHERE status = 'queued' AND updated_at < ?`, cutoff)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'failed', error_code = 'outcome_unknown',
		error_message = 'Publishing was interrupted: it may have gone out. Check the account; to send it again, use a new Idempotency-Key', updated_at = ?
		WHERE id = ?`, now(), id); err != nil {
				return err
			}
			if err := s.postEvent(ctx, tx, id, EventPostFailed); err != nil {
				return err
			}
		}
		n = int64(len(ids))
		return nil
	})
	return n, err
}

// ───────── key management ─────────

type KeyInfo struct {
	OrgID, OrgName, HashPrefix string
	Scope                      Scope
	CreatedAt                  time.Time
	Revoked                    bool
}

// ListKeys returns every API key by organisation; the secret itself is never stored.
func (s *Store) ListKeys(ctx context.Context) ([]KeyInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT o.id, o.name, k.hash, k.scope, k.created_at, k.revoked_at FROM api_keys k
		JOIN organizations o ON o.id = k.org_id ORDER BY k.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KeyInfo
	for rows.Next() {
		var k KeyInfo
		var hash string
		var created, revoked sql.NullString
		if err := rows.Scan(&k.OrgID, &k.OrgName, &hash, &k.Scope, &created, &revoked); err != nil {
			return nil, err
		}
		k.HashPrefix, k.Revoked = hash[:12], revoked.Valid
		if t := parseTime(created); t != nil {
			k.CreatedAt = *t
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// RevokeKey revokes the one active key whose hash starts with prefix (from ListKeys).
// The prefix must be at least 8 characters and match exactly one key.
func (s *Store) RevokeKey(ctx context.Context, prefix string) (KeyInfo, error) {
	if len(prefix) < 8 {
		return KeyInfo{}, errors.New("give at least 8 characters of the key id shown by keys list")
	}
	keys, err := s.ListKeys(ctx)
	if err != nil {
		return KeyInfo{}, err
	}
	var match []KeyInfo
	for _, k := range keys {
		if strings.HasPrefix(k.HashPrefix, prefix) || strings.HasPrefix(prefix, k.HashPrefix) {
			match = append(match, k)
		}
	}
	if len(match) == 0 {
		return KeyInfo{}, ErrNotFound
	}
	if len(match) > 1 {
		return KeyInfo{}, errors.New("that prefix matches several keys; give more characters")
	}
	if match[0].Revoked {
		return match[0], errors.New("that key is already revoked")
	}
	_, err = s.db.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ? WHERE hash LIKE ? AND revoked_at IS NULL`, now(), match[0].HashPrefix+"%")
	return match[0], err
}

// AddKey issues an additional key for an existing organisation (rotation: add, switch, then revoke the old).
func (s *Store) AddKey(ctx context.Context, orgID string, scope Scope) (string, error) {
	if !scope.Valid() {
		return "", fmt.Errorf("unknown scope %q: use read, publish or manage", scope)
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM organizations WHERE id = ?`, orgID).Scan(&exists); err != nil {
		return "", err
	}
	if exists == 0 {
		return "", ErrNotFound
	}
	key := NewAPIKey()
	_, err := s.db.ExecContext(ctx, `INSERT INTO api_keys (hash, org_id, created_at, scope) VALUES (?, ?, ?, ?)`, HashKey(key), orgID, now(), scope)
	return key, err
}

// CancelPost stops a post that has not gone out: scheduled, pending, or failed. It reports the
// post as it stands afterwards and whether this call cancelled it. A post being published
// (queued) or already published is left alone.
func (s *Store) CancelPost(ctx context.Context, orgID, id string) (Post, bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE posts SET status = 'cancelled', updated_at = ?
		WHERE org_id = ? AND id = ? AND status IN ('scheduled', 'pending', 'failed')`, now(), orgID, id)
	if err != nil {
		return Post{}, false, err
	}
	n, _ := res.RowsAffected()
	p, err := s.Post(ctx, orgID, id)
	return p, n == 1, err
}
