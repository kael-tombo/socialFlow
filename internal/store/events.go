package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Events written here are delivered to the operator's webhook (WEBHOOK_URL) by the server's
// deliverer (docs: README "Webhooks"; Banyan ADR-07). Each is written in the same transaction as
// the state change it reports, so a change is never recorded without its event, and an event is
// never sent for a change that was rolled back.

const eventsSchema = `
CREATE TABLE IF NOT EXISTS webhook_events (
  id TEXT PRIMARY KEY, type TEXT NOT NULL, org_id TEXT NOT NULL, payload TEXT NOT NULL,
  created_at TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_attempt_at TEXT NOT NULL,
  delivered_at TEXT, dead_at TEXT, last_error TEXT);
CREATE INDEX IF NOT EXISTS webhook_events_due ON webhook_events (delivered_at, dead_at, next_attempt_at);
`

// Event types. Names follow the envelope in Banyan's docs/ecosystem review §8.
const (
	EventPostPublished    = "social.content.published"
	EventPostFailed       = "social.content.failed"
	EventAccountExpiring  = "social.account.expiring"
	EventAccountReconnect = "social.account.reconnect_required"
	eventSource           = "socialflow-lite"
	eventSchemaVersion    = 1
)

// Event is one outbox row, ready to send.
type Event struct {
	ID, Type, OrgID, Payload string
	Attempts                 int
}

type envelope struct {
	ID            string         `json:"id"`
	Type          string         `json:"type"`
	SchemaVersion int            `json:"schema_version"`
	OccurredAt    string         `json:"occurred_at"`
	Source        string         `json:"source"`
	Tenant        string         `json:"tenant"`
	CorrelationID string         `json:"correlation_id,omitempty"`
	Subject       map[string]any `json:"subject"`
	Data          map[string]any `json:"data"`
}

func (s *Store) enqueue(ctx context.Context, tx *sql.Tx, typ, orgID, correlationID string, subject, data map[string]any) error {
	if !s.Events {
		return nil
	}
	t := now()
	ev := envelope{ID: RandomID("evt_"), Type: typ, SchemaVersion: eventSchemaVersion, OccurredAt: t, Source: eventSource,
		Tenant: orgID, CorrelationID: correlationID, Subject: subject, Data: data}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO webhook_events (id, type, org_id, payload, created_at, next_attempt_at) VALUES (?, ?, ?, ?, ?, ?)`,
		ev.ID, typ, orgID, string(raw), t, t)
	return err
}

// postEvent reports a post's final state. It reads the post inside tx, after the update.
func (s *Store) postEvent(ctx context.Context, tx *sql.Tx, id, typ string) error {
	if !s.Events {
		return nil
	}
	p, err := scanPost(tx.QueryRowContext(ctx, `SELECT `+postCols+` FROM posts WHERE id = ?`, id))
	if err != nil {
		return err
	}
	data := map[string]any{"post_id": p.ID, "idempotency_key": p.IdemKey, "platform": p.Platform, "account_id": p.AccountID,
		"status": p.Status, "url": nil, "external_ids": p.ExternalIDs, "error": nil}
	if p.URL != "" {
		data["url"] = p.URL
	}
	if p.ErrorCode != "" {
		data["error"] = map[string]string{"code": p.ErrorCode, "message": p.ErrorMessage}
	}
	if p.ExternalIDs == nil {
		data["external_ids"] = []string{}
	}
	return s.enqueue(ctx, tx, typ, p.OrgID, p.IdemKey, map[string]any{"kind": "post", "id": p.ID}, data)
}

func (s *Store) accountEvent(ctx context.Context, tx *sql.Tx, a Account, typ string) error {
	var exp any
	if a.TokenExpiresAt != nil {
		exp = a.TokenExpiresAt.UTC().Format(time.RFC3339)
	}
	return s.enqueue(ctx, tx, typ, a.OrgID, "", map[string]any{"kind": "account", "id": a.ID},
		map[string]any{"account_id": a.ID, "platform": a.Platform, "handle": a.Handle, "token_expires_at": exp})
}

// inTx runs f in one transaction. The store has a single connection, so f must use tx only.
func (s *Store) inTx(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// DueEvents lists undelivered, live events whose next attempt is due.
func (s *Store) DueEvents(ctx context.Context, at time.Time, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, type, org_id, payload, attempts FROM webhook_events
		WHERE delivered_at IS NULL AND dead_at IS NULL AND next_attempt_at <= ? ORDER BY created_at LIMIT ?`,
		at.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Type, &e.OrgID, &e.Payload, &e.Attempts); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) MarkEventDelivered(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE webhook_events SET delivered_at = ?, attempts = attempts + 1, last_error = NULL WHERE id = ?`, now(), id)
	return err
}

// MarkEventFailed records a failed delivery: retried at next, or dead when dead is true. A dead
// event stays in the table for an operator to inspect.
func (s *Store) MarkEventFailed(ctx context.Context, id, reason string, next time.Time, dead bool) error {
	if dead {
		_, err := s.db.ExecContext(ctx, `UPDATE webhook_events SET attempts = attempts + 1, last_error = ?, dead_at = ? WHERE id = ?`, reason, now(), id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE webhook_events SET attempts = attempts + 1, last_error = ?, next_attempt_at = ? WHERE id = ?`,
		reason, next.UTC().Format(time.RFC3339Nano), id)
	return err
}

// PruneDeliveredEvents removes delivered events older than the cutoff.
func (s *Store) PruneDeliveredEvents(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM webhook_events WHERE delivered_at IS NOT NULL AND delivered_at < ?`, olderThan.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ExpiringAccounts lists active accounts whose token expires before t, that cannot renew by then,
// and that have not been reported for this expiry yet.
func (s *Store) ExpiringAccounts(ctx context.Context, before time.Time) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE status = 'active' AND token_expires_at IS NOT NULL
		AND token_expires_at < ? AND (expiry_notified_for IS NULL OR expiry_notified_for != token_expires_at) ORDER BY token_expires_at LIMIT 100`,
		before.UTC().Format(time.RFC3339Nano))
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

// NoteExpiring emits social.account.expiring once per token expiry.
func (s *Store) NoteExpiring(ctx context.Context, a Account) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE accounts SET expiry_notified_for = token_expires_at WHERE id = ?
			AND (expiry_notified_for IS NULL OR expiry_notified_for != token_expires_at)`, a.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return s.accountEvent(ctx, tx, a, EventAccountExpiring)
	})
}
