package oidcop

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/masapico/minihub/internal/config"
	"github.com/masapico/minihub/internal/storage/storetest"
)

func newTestStorage(t *testing.T) (*opStorage, *time.Time) {
	t.Helper()
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := newStorage(context.Background(), store, &config.OIDCProvider{Clients: []config.OIDCClient{{ID: "hrns"}}}, "/hub", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, &now
}

func pkceRequest() *oidc.AuthRequest {
	return &oidc.AuthRequest{ClientID: "hrns", ResponseType: oidc.ResponseTypeCode, Scopes: []string{"openid"}, CodeChallenge: "abc", CodeChallengeMethod: oidc.CodeChallengeMethodS256}
}

func TestAuthorizationCodeExpiresAfterSixtySeconds(t *testing.T) {
	s, now := newTestStorage(t)
	ctx := context.Background()
	for _, wait := range []time.Duration{codeTTL, codeTTL + time.Second} {
		req, err := s.CreateAuthRequest(ctx, pkceRequest(), "")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveAuthCode(ctx, req.GetID(), "code"); err == nil {
			t.Fatal("code saved before login completed")
		}
		if err := s.completeLogin(req.GetID(), "alice", *now); err != nil {
			t.Fatal(err)
		}
		if err := s.completeLogin(req.GetID(), "mallory", *now); err == nil {
			t.Fatal("completed request was reassigned")
		}
		code := "code-" + wait.String()
		if err := s.SaveAuthCode(ctx, req.GetID(), code); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(wait)
		got, err := s.AuthRequestByCode(ctx, code)
		if wait == codeTTL && (err != nil || got.GetSubject() != "alice") {
			t.Fatalf("code at TTL: %v %v", got, err)
		}
		if wait > codeTTL && err == nil {
			t.Fatal("expired code accepted")
		}
	}
}

func TestAuthorizationRequestExpiresAndIsBounded(t *testing.T) {
	s, now := newTestStorage(t)
	ctx := context.Background()
	req, err := s.CreateAuthRequest(ctx, pkceRequest(), "")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(authRequestTTL + time.Second)
	if _, err := s.AuthRequestByID(ctx, req.GetID()); err == nil {
		t.Fatal("expired request found")
	}
	s.mu.Lock()
	for i := 0; i < maxPendingRequests; i++ {
		s.requests[string(rune(i))+"x"] = &authRequest{CreatedAt: *now}
	}
	s.mu.Unlock()
	if _, err := s.CreateAuthRequest(ctx, pkceRequest(), ""); err == nil {
		t.Fatal("pending request limit not enforced")
	}
	*now = now.Add(authRequestTTL + time.Second)
	if _, err := s.CreateAuthRequest(ctx, pkceRequest(), ""); err != nil {
		t.Fatalf("expired requests were not purged: %v", err)
	}
}
