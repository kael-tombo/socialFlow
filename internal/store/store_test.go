package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestKeyRotation(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	org, oldKey, err := st.CreateOrgWithKey(ctx, "Banyan")
	if err != nil {
		t.Fatal(err)
	}
	newKey, err := st.AddKey(ctx, org.ID, ScopeManage)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddKey(ctx, "org_missing", ScopeManage); !errors.Is(err, ErrNotFound) {
		t.Fatalf("adding a key to a missing org: %v", err)
	}
	if _, err := st.RevokeKey(ctx, "abc"); err == nil {
		t.Fatal("a short prefix must be refused")
	}
	if _, err := st.RevokeKey(ctx, HashKey(oldKey)[:12]); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OrgByKey(ctx, oldKey); !errors.Is(err, ErrNotFound) {
		t.Fatal("the revoked key must stop working")
	}
	if got, err := st.OrgByKey(ctx, newKey); err != nil || got.ID != org.ID {
		t.Fatalf("the new key must keep working: %v", err)
	}
	if _, err := st.RevokeKey(ctx, HashKey(oldKey)[:12]); err == nil {
		t.Fatal("revoking twice must say so")
	}
	keys, _ := st.ListKeys(ctx)
	if len(keys) != 2 || !keys[0].Revoked || keys[1].Revoked {
		t.Fatalf("keys: %+v", keys)
	}
}

func TestOpenAddsRefreshColumnsToAnOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	// The accounts table as the first release created it.
	if _, err := old.Exec(`CREATE TABLE organizations (id TEXT PRIMARY KEY, name TEXT NOT NULL, created_at TEXT NOT NULL);
		CREATE TABLE accounts (id TEXT PRIMARY KEY, org_id TEXT NOT NULL, platform TEXT NOT NULL, external_id TEXT NOT NULL,
		handle TEXT NOT NULL, status TEXT NOT NULL, token TEXT, token_expires_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		UNIQUE (org_id, platform, external_id));
		INSERT INTO organizations VALUES ('org_1', 'Banyan', '2026-11-01T00:00:00Z');
		INSERT INTO accounts VALUES ('acc_1', 'org_1', 'linkedin', 'abc', 'Ada', 'active', 'sealed', NULL, '2026-11-01T00:00:00Z', '2026-11-01T00:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for i := 0; i < 2; i++ { // opening twice must be harmless
		st, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		a, err := st.Account(context.Background(), "org_1", "acc_1")
		if err != nil || a.SealedRefresh != "" || a.SealedToken != "sealed" {
			t.Fatalf("existing account after migration: %+v %v", a, err)
		}
		st.Close()
	}
}

func TestKeyScopes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	// The tables as the first release created them, with a key in use.
	if _, err := old.Exec(`CREATE TABLE organizations (id TEXT PRIMARY KEY, name TEXT NOT NULL, created_at TEXT NOT NULL);
		CREATE TABLE api_keys (hash TEXT PRIMARY KEY, org_id TEXT NOT NULL, created_at TEXT NOT NULL, revoked_at TEXT);
		INSERT INTO organizations VALUES ('org_1', 'Banyan', '2026-11-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO api_keys (hash, org_id, created_at) VALUES (?, 'org_1', '2026-11-01T00:00:00Z')`, HashKey("sfl_old")); err != nil {
		t.Fatal(err)
	}
	old.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if o, err := st.OrgByKey(ctx, "sfl_old"); err != nil || !o.Scope.Allows(ScopeManage) {
		t.Fatalf("an existing key must keep every right: %+v %v", o, err)
	}
	read, err := st.AddKey(ctx, "org_1", ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	if o, err := st.OrgByKey(ctx, read); err != nil || !o.Scope.Allows(ScopeRead) || o.Scope.Allows(ScopePublish) {
		t.Fatalf("read key: %+v %v", o, err)
	}
	if _, err := st.AddKey(ctx, "org_1", "admin"); err == nil {
		t.Fatal("an unknown scope must be refused")
	}
	if Scope("admin").Allows(ScopeRead) || Scope("").Allows(ScopeRead) || ScopeManage.Allows("admin") {
		t.Fatal("an unknown scope must grant nothing")
	}
	if keys, _ := st.ListKeys(ctx); len(keys) != 2 || keys[0].Scope != ScopeManage || keys[1].Scope != ScopeRead {
		t.Fatalf("keys: %+v", keys)
	}
}
