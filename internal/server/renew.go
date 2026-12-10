package server

import (
	"context"
	"errors"
	"time"

	"github.com/kael-tombo/socialflow-lite/internal/providers"
)

const (
	// renewWindow is how far ahead of expiry an access token is renewed. A week leaves room for
	// LinkedIn being down for a day or two without any post failing.
	renewWindow = 7 * 24 * time.Hour
	renewEvery  = time.Hour
)

// RenewTokens renews LinkedIn access tokens that expire within renewWindow of at, for accounts that
// hold a refresh token. Accounts without one are untouched: they expire as before, and the member
// reconnects. A transient failure is retried on the next pass; a refused refresh token is dropped,
// so the account falls back to expiring and reconnecting rather than retrying forever.
func (s *Server) RenewTokens(ctx context.Context, at time.Time) {
	if !s.LinkedIn.Configured() {
		return
	}
	due, err := s.Store.AccountsToRenew(ctx, at.Add(renewWindow))
	if err != nil {
		s.Log.Error("token renewal", "err", err)
		return
	}
	for _, a := range due {
		if a.Platform != "linkedin" {
			continue
		}
		if !a.Renewable(at) {
			_ = s.Store.SetRefresh(ctx, a.ID, "", time.Time{})
			s.Log.Info("linkedin refresh token expired; the account must be reconnected", "account", a.ID)
			continue
		}
		refresh, err := s.Sealer.Open(a.SealedRefresh)
		if err != nil {
			_ = s.Store.SetRefresh(ctx, a.ID, "", time.Time{})
			s.Log.Warn("stored linkedin refresh token is unreadable; dropped", "account", a.ID)
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		g, err := s.LinkedIn.Refresh(callCtx, refresh)
		cancel()
		if err != nil {
			var e *providers.Error
			if errors.As(err, &e) && e.Retryable() {
				s.Log.Warn("linkedin token renewal will retry", "account", a.ID, "code", e.Code)
				continue
			}
			_ = s.Store.SetRefresh(ctx, a.ID, "", time.Time{})
			s.Log.Warn("linkedin refused the refresh token; the account must be reconnected before it expires", "account", a.ID, "err", err)
			continue
		}
		sealedToken, err := s.Sealer.Seal(g.AccessToken)
		if err != nil {
			s.Log.Error("sealing renewed token", "account", a.ID, "err", err)
			continue
		}
		// LinkedIn returns the refresh token again with its remaining lifetime; keep the old one if not.
		sealedRefresh, refreshExp := a.SealedRefresh, time.Time{}
		if a.RefreshExpiresAt != nil {
			refreshExp = *a.RefreshExpiresAt
		}
		if g.RefreshToken != "" {
			if sealedRefresh, err = s.Sealer.Seal(g.RefreshToken); err != nil {
				s.Log.Error("sealing refresh token", "account", a.ID, "err", err)
				continue
			}
			refreshExp = g.RefreshExpiresAt
		}
		if err := s.Store.RenewToken(ctx, a.ID, sealedToken, g.ExpiresAt, sealedRefresh, refreshExp); err != nil {
			s.Log.Error("saving renewed token", "account", a.ID, "err", err)
			continue
		}
		s.Log.Info("linkedin token renewed", "account", a.ID, "expires_at", g.ExpiresAt.Format(time.RFC3339))
	}
}
