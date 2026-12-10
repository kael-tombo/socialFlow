package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Webhook delivers outbox events to one operator-configured endpoint (WEBHOOK_URL), signed with
// WEBHOOK_SECRET. Delivery is at least once: the receiver dedupes on X-SocialFlow-Event-Id.
//
//	X-SocialFlow-Event-Id:  evt_…
//	X-SocialFlow-Timestamp: unix seconds
//	X-SocialFlow-Signature: v1=<hex HMAC-SHA256(secret, timestamp + "." + body)>
type Webhook struct {
	URL    string
	Secret string
	HTTP   *http.Client
}

const (
	webhookMaxAttempts = 10
	webhookBatch       = 20
	webhookRetention   = 30 * 24 * time.Hour
	// expiringNotice is how long before a token expires the operator hears about it, when the
	// token cannot be renewed by then.
	expiringNotice = 7 * 24 * time.Hour
)

// Sign returns the v1 signature for body at timestamp ts.
func Sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", ts)
	mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

func webhookRetryDelay(attempt int) time.Duration {
	return min(30*time.Second<<max(0, attempt-1), 6*time.Hour)
}

// RunWebhooks delivers due events until ctx ends.
func (s *Server) RunWebhooks(ctx context.Context, every time.Duration) {
	if s.Webhook == nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.DeliverWebhooks(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// DeliverWebhooks sends one batch of due events.
func (s *Server) DeliverWebhooks(ctx context.Context, at time.Time) {
	if s.Webhook == nil {
		return
	}
	due, err := s.Store.DueEvents(ctx, at, webhookBatch)
	if err != nil {
		s.Log.Error("webhooks", "err", err)
		return
	}
	for _, ev := range due {
		reason := s.send(ctx, ev.ID, []byte(ev.Payload))
		if reason == "" {
			if err := s.Store.MarkEventDelivered(ctx, ev.ID); err != nil {
				s.Log.Error("webhook delivered but not recorded", "event", ev.ID, "err", err)
			}
			continue
		}
		attempt := ev.Attempts + 1
		dead := attempt >= webhookMaxAttempts
		if err := s.Store.MarkEventFailed(ctx, ev.ID, reason, at.Add(webhookRetryDelay(attempt)), dead); err != nil {
			s.Log.Error("webhook failure not recorded", "event", ev.ID, "err", err)
		}
		if dead {
			s.Log.Error("webhook event dead after retries", "event", ev.ID, "type", ev.Type, "reason", reason)
		} else {
			s.Log.Warn("webhook delivery failed; will retry", "event", ev.ID, "attempt", attempt, "reason", reason)
		}
	}
}

// send posts one event and returns "" on a 2xx, otherwise a short reason.
func (s *Server) send(ctx context.Context, id string, body []byte) string {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Webhook.URL, bytes.NewReader(body))
	if err != nil {
		return "bad webhook URL"
	}
	ts := time.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "socialflow-lite")
	req.Header.Set("X-SocialFlow-Event-Id", id)
	req.Header.Set("X-SocialFlow-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-SocialFlow-Signature", Sign(s.Webhook.Secret, ts, body))
	client := s.Webhook.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "endpoint unreachable"
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "endpoint answered " + strconv.Itoa(resp.StatusCode)
	}
	return ""
}

// NoteExpiringAccounts emits social.account.expiring for tokens that end within expiringNotice of
// at and will not be renewed by then. Each expiry is reported once.
func (s *Server) NoteExpiringAccounts(ctx context.Context, at time.Time) {
	if s.Webhook == nil {
		return
	}
	list, err := s.Store.ExpiringAccounts(ctx, at.Add(expiringNotice))
	if err != nil {
		s.Log.Error("expiring accounts", "err", err)
		return
	}
	for _, a := range list {
		if a.TokenExpiresAt != nil && a.Renewable(*a.TokenExpiresAt) {
			continue // the renewal pass will extend it
		}
		if err := s.Store.NoteExpiring(ctx, a); err != nil {
			s.Log.Error("noting expiring account", "account", a.ID, "err", err)
		}
	}
}

// hourly is the slow maintenance pass: renew tokens, report expiries, prune delivered events.
func (s *Server) hourly(ctx context.Context, at time.Time) {
	s.RenewTokens(ctx, at)
	s.NoteExpiringAccounts(ctx, at)
	if n, err := s.Store.PruneDeliveredEvents(ctx, at.Add(-webhookRetention)); err == nil && n > 0 {
		s.Log.Info("pruned delivered webhook events", "count", n)
	}
}
