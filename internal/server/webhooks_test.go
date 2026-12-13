package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef"

// receiver plays the operator's webhook endpoint (Banyan).
type receiver struct {
	mu     sync.Mutex
	events []map[string]any
	status int // answer with this status when set
	calls  int
	badSig int
}

func (rc *receiver) start(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		rc.calls++
		body, _ := io.ReadAll(r.Body)
		ts, _ := strconv.ParseInt(r.Header.Get("X-SocialFlow-Timestamp"), 10, 64)
		if r.Header.Get("X-SocialFlow-Signature") != Sign(testSecret, ts, body) || r.Header.Get("X-SocialFlow-Event-Id") == "" {
			rc.badSig++
			w.WriteHeader(401)
			return
		}
		if rc.status != 0 {
			w.WriteHeader(rc.status)
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(body, &ev)
		if ev["id"] != r.Header.Get("X-SocialFlow-Event-Id") {
			t.Errorf("event id header %q does not match body %v", r.Header.Get("X-SocialFlow-Event-Id"), ev["id"])
		}
		rc.events = append(rc.events, ev)
		w.WriteHeader(204)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func withWebhook(t *testing.T) (*env, *receiver) {
	e := newEnv(t)
	rc := &receiver{}
	srv := rc.start(t)
	e.srv.Webhook = &Webhook{URL: srv.URL, Secret: testSecret, HTTP: srv.Client()}
	e.srv.Store.Events = true
	return e, rc
}

func (rc *receiver) types() []string {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	var out []string
	for _, e := range rc.events {
		out = append(out, e["type"].(string))
	}
	return out
}

func TestPublishedPostIsDeliveredSigned(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn()
	p := e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "hello"}, map[string]string{"Idempotency-Key": "pub_1"})
	e.srv.DeliverWebhooks(context.Background(), time.Now())

	if len(rc.events) != 1 || rc.badSig != 0 {
		t.Fatalf("want one signed event, got %d events, %d bad signatures", len(rc.events), rc.badSig)
	}
	ev := rc.events[0]
	data := ev["data"].(map[string]any)
	if ev["type"] != "social.content.published" || ev["schema_version"].(float64) != 1 || ev["source"] != "socialflow-lite" ||
		ev["correlation_id"] != "pub_1" || ev["tenant"] != e.orgID() || data["post_id"] != p.body["id"] ||
		data["status"] != "published" || data["url"] == nil {
		t.Fatalf("unexpected envelope: %v", ev)
	}

	// Replaying the request returns the stored post and emits nothing new.
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "hello"}, map[string]string{"Idempotency-Key": "pub_1"})
	e.srv.DeliverWebhooks(context.Background(), time.Now())
	if len(rc.events) != 1 {
		t.Fatalf("a replay must not emit a second event, got %v", rc.types())
	}
}

func TestFailedPostIsReported(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn()
	e.fake.liStatus = 422
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "rejected"}, map[string]string{"Idempotency-Key": "f1"})
	e.srv.DeliverWebhooks(context.Background(), time.Now())
	if got := rc.types(); len(got) != 1 || got[0] != "social.content.failed" {
		t.Fatalf("want one failed event, got %v", got)
	}
	errObj := rc.events[0]["data"].(map[string]any)["error"].(map[string]any)
	if errObj["code"] != "validation" {
		t.Fatalf("failed event should carry the error code: %v", errObj)
	}
}

func TestRejectedTokenEmitsReconnectOnce(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn()
	e.fake.liStatus = 401
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "a"}, map[string]string{"Idempotency-Key": "r1"})
	e.srv.DeliverWebhooks(context.Background(), time.Now())
	n := 0
	for _, typ := range rc.types() {
		if typ == "social.account.reconnect_required" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want exactly one reconnect event, got %v", rc.types())
	}
}

func TestFailedDeliveryBacksOffThenSucceeds(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn()
	rc.status = 500
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "x"}, map[string]string{"Idempotency-Key": "b1"})
	now := time.Now()
	e.srv.DeliverWebhooks(context.Background(), now)
	e.srv.DeliverWebhooks(context.Background(), now.Add(5*time.Second)) // not due yet
	if rc.calls != 1 {
		t.Fatalf("a failed delivery must wait for its backoff, got %d calls", rc.calls)
	}
	rc.status = 0
	e.srv.DeliverWebhooks(context.Background(), now.Add(time.Minute))
	if len(rc.events) != 1 {
		t.Fatalf("the retry should deliver, got %d events", len(rc.events))
	}
}

func TestDeliveryStopsAfterMaxAttempts(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn()
	rc.status = 503
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "x"}, map[string]string{"Idempotency-Key": "d1"})
	at := time.Now()
	for i := 0; i < webhookMaxAttempts+3; i++ {
		e.srv.DeliverWebhooks(context.Background(), at)
		at = at.Add(7 * time.Hour)
	}
	if rc.calls != webhookMaxAttempts {
		t.Fatalf("want %d attempts then dead, got %d", webhookMaxAttempts, rc.calls)
	}
}

func TestExpiringAccountIsReportedOnce(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn() // ~60-day token, no refresh token
	soon := time.Now().Add(55 * 24 * time.Hour)
	e.srv.NoteExpiringAccounts(context.Background(), soon)
	e.srv.NoteExpiringAccounts(context.Background(), soon)
	e.srv.DeliverWebhooks(context.Background(), time.Now())
	if got := rc.types(); len(got) != 1 || got[0] != "social.account.expiring" {
		t.Fatalf("want one expiring event, got %v", got)
	}
}

func TestRenewableAccountIsNotReportedExpiring(t *testing.T) {
	e, rc := withWebhook(t)
	e.fake.issueRefresh = true
	e.connectLinkedIn()
	e.srv.NoteExpiringAccounts(context.Background(), time.Now().Add(55*24*time.Hour))
	e.srv.DeliverWebhooks(context.Background(), time.Now())
	if len(rc.events) != 0 {
		t.Fatalf("a renewable account must not be reported as expiring: %v", rc.types())
	}
}

func TestNoWebhookWritesNoEvents(t *testing.T) {
	e := newEnv(t) // Events off
	e.connectLinkedIn()
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "x"}, map[string]string{"Idempotency-Key": "n1"})
	due, err := e.srv.Store.DueEvents(context.Background(), time.Now().Add(time.Hour), 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("without a webhook no event rows should exist: %d %v", len(due), err)
	}
}

func TestInterruptedPostIsReportedFailedAfterRecovery(t *testing.T) {
	e, rc := withWebhook(t)
	e.connectLinkedIn()
	ctx := context.Background()
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	e.call("POST", "/v1/posts", e.key, map[string]string{"channel": "linkedin", "text": "s", "scheduled_at": at}, map[string]string{"Idempotency-Key": "crash_ev"})
	post, err := e.srv.Store.PostByIdemKey(ctx, e.orgID(), "crash_ev")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := e.srv.Store.Claim(ctx, post.ID, "scheduled"); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	time.Sleep(2 * time.Millisecond)
	if n, err := e.srv.Store.RecoverStuck(ctx, 0); err != nil || n != 1 {
		t.Fatalf("recover: %d %v", n, err)
	}
	e.srv.DeliverWebhooks(ctx, time.Now())
	if got := rc.types(); len(got) != 1 || got[0] != "social.content.failed" {
		t.Fatalf("an interrupted post must be reported failed, got %v", got)
	}
	if code := rc.events[0]["data"].(map[string]any)["error"].(map[string]any)["code"]; code != "outcome_unknown" {
		t.Fatalf("the failure must say the outcome is unknown, got %v", code)
	}
}
