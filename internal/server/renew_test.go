package server

import (
	"context"
	"testing"
	"time"
)

func (e *env) linkedInAccount() (id string, exp time.Time) {
	e.t.Helper()
	for _, a := range e.call("GET", "/v1/accounts", e.key, nil, nil).body["accounts"].([]any) {
		m := a.(map[string]any)
		if m["platform"] == "linkedin" {
			t, _ := time.Parse(time.RFC3339Nano, m["token_expires_at"].(string))
			return m["id"].(string), t
		}
	}
	e.t.Fatal("no linkedin account")
	return "", time.Time{}
}

func TestTokenWithoutRefreshIsNeverRenewed(t *testing.T) {
	e := newEnv(t)
	e.connectLinkedIn() // a self-serve app: no refresh token
	e.srv.RenewTokens(context.Background(), time.Now().Add(59*24*time.Hour))
	if e.fake.refreshCalls != 0 {
		t.Fatalf("an account without a refresh token must not call LinkedIn, got %d calls", e.fake.refreshCalls)
	}
}

func TestRefreshTokenRenewsBeforeExpiry(t *testing.T) {
	e := newEnv(t)
	e.fake.issueRefresh = true
	e.connectLinkedIn()
	id, before := e.linkedInAccount()

	// Not yet inside the renewal window: nothing happens.
	e.srv.RenewTokens(context.Background(), time.Now())
	if e.fake.refreshCalls != 0 {
		t.Fatalf("renewed %d times outside the window", e.fake.refreshCalls)
	}

	// Pretend the token expires in three days, then run a pass.
	sealed, _ := e.srv.Sealer.Seal("li-token")
	acc, _ := e.srv.Store.Account(context.Background(), e.orgID(), id)
	soon := time.Now().Add(72 * time.Hour)
	if err := e.srv.Store.RenewToken(context.Background(), id, sealed, soon, acc.SealedRefresh, *acc.RefreshExpiresAt); err != nil {
		t.Fatal(err)
	}
	e.srv.RenewTokens(context.Background(), time.Now())
	if e.fake.refreshCalls != 1 {
		t.Fatalf("expected one renewal, got %d", e.fake.refreshCalls)
	}
	if _, after := e.linkedInAccount(); after.Before(before.Add(-time.Minute)) {
		t.Fatalf("expiry should move ~60 days out again, got %v", after)
	}
}

func TestSchedulingPastExpiryIsAllowedWhenRenewable(t *testing.T) {
	e := newEnv(t)
	e.fake.issueRefresh = true
	e.connectLinkedIn()
	far := time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)
	r := e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "next quarter", "scheduled_at": far}, map[string]string{"Idempotency-Key": "far1"})
	if r.status != 201 {
		t.Fatalf("a renewable account may schedule past the access token's expiry: %d %s", r.status, r.raw)
	}
}

func TestRefusedRefreshTokenIsDroppedNotRetried(t *testing.T) {
	e := newEnv(t)
	e.fake.issueRefresh = true
	e.fake.refreshStatus = 400
	e.connectLinkedIn()
	at := time.Now().Add(58 * 24 * time.Hour)
	e.srv.RenewTokens(context.Background(), at)
	e.srv.RenewTokens(context.Background(), at)
	if e.fake.refreshCalls != 1 {
		t.Fatalf("a refused refresh token must be dropped after one try, got %d calls", e.fake.refreshCalls)
	}
	id, _ := e.linkedInAccount()
	if acc, _ := e.srv.Store.Account(context.Background(), e.orgID(), id); acc.SealedRefresh != "" {
		t.Fatal("the refused refresh token is still stored")
	}
}

func TestTransientRefreshFailureRetriesNextPass(t *testing.T) {
	e := newEnv(t)
	e.fake.issueRefresh = true
	e.fake.refreshStatus = 503
	e.connectLinkedIn()
	at := time.Now().Add(58 * 24 * time.Hour)
	e.srv.RenewTokens(context.Background(), at)
	e.fake.refreshStatus = 0
	e.srv.RenewTokens(context.Background(), at)
	if e.fake.refreshCalls != 2 {
		t.Fatalf("a transient failure should be retried on the next pass, got %d calls", e.fake.refreshCalls)
	}
}

func TestReconnectWithoutRefreshClearsTheOldOne(t *testing.T) {
	e := newEnv(t)
	e.fake.issueRefresh = true
	e.connectLinkedIn()
	e.fake.issueRefresh = false
	e.connectLinkedIn()
	id, _ := e.linkedInAccount()
	if acc, _ := e.srv.Store.Account(context.Background(), e.orgID(), id); acc.SealedRefresh != "" {
		t.Fatal("a reconnect that came without a refresh token must not keep the previous grant's")
	}
}
