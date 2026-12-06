package oidcop_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/masapico/minihub/internal/domain"
)

func (h *harness) userinfoStatus(accessToken string) int {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, h.issuer+"/oidc/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (h *harness) updateClient(mutate func(*domain.OIDCClient)) {
	h.t.Helper()
	ctx := context.Background()
	c, err := h.store.GetOIDCClient(ctx, clientID)
	if err != nil {
		h.t.Fatal(err)
	}
	mutate(c)
	if err := h.store.SaveOIDCClient(ctx, c); err != nil {
		h.t.Fatal(err)
	}
}

// A client registered while minihub runs can be used at once.
func TestClientRegisteredAtRuntimeSignsIn(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	registered, err := h.store.GetOIDCClient(ctx, clientID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.DeleteOIDCClient(ctx, clientID); err != nil {
		t.Fatal(err)
	}
	h.assertAuthorizeRejected()
	if apps, _ := h.provider.Apps(ctx, nil); len(apps) != 0 {
		t.Fatalf("apps=%v", apps)
	}
	if err := h.store.SaveOIDCClient(ctx, registered); err != nil {
		t.Fatal(err)
	}
	if status, body := h.exchange(h.code("alice"), verifier, clientSecret); status != http.StatusOK {
		t.Fatalf("status=%d body=%v", status, body)
	}
	if apps, _ := h.provider.Apps(ctx, nil); len(apps) != 1 {
		t.Fatalf("apps=%v", apps)
	}
}

// assertAuthorizeRejected checks that /authorize does not start a sign-in
// for the test client.
func (h *harness) assertAuthorizeRejected() {
	h.t.Helper()
	resp := h.get(h.newBrowser(), "/hub/oidc/authorize?"+h.authorizeParams().Encode())
	if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "/hub/oidc/login?") {
		h.t.Fatalf("client accepted: %s", loc)
	}
}

// Disabling a client stops new sign-ins, token exchange and userinfo for
// tokens already issued, and removes it from the app menu, without a restart.
func TestDisabledClientIsRejectedImmediately(t *testing.T) {
	h := newHarness(t, nil)
	status, body := h.exchange(h.code("alice"), verifier, clientSecret)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%v", status, body)
	}
	accessToken := body["access_token"].(string)
	if got := h.userinfoStatus(accessToken); got != http.StatusOK {
		t.Fatalf("userinfo before disable=%d", got)
	}
	pending := h.code("alice")
	h.updateClient(func(c *domain.OIDCClient) { c.Enabled = false })
	if status, _ := h.exchange(pending, verifier, clientSecret); status == http.StatusOK {
		t.Fatal("code exchanged for a disabled client")
	}
	if got := h.userinfoStatus(accessToken); got == http.StatusOK {
		t.Fatal("userinfo answered for a disabled client")
	}
	h.assertAuthorizeRejected()
	if apps, _ := h.provider.Apps(context.Background(), []string{"org-shuno"}); len(apps) != 0 {
		t.Fatalf("apps=%v", apps)
	}
	h.updateClient(func(c *domain.OIDCClient) { c.Enabled = true })
	if status, _ := h.exchange(h.code("alice"), verifier, clientSecret); status != http.StatusOK {
		t.Fatalf("re-enabled status=%d", status)
	}
}

// A client disabled while the person is on the login page gets an error page
// instead of a code.
func TestClientDisabledDuringLoginShowsErrorPage(t *testing.T) {
	h := newHarness(t, nil)
	browser := h.newBrowser()
	h.signIn(browser, "alice")
	bridge := h.startAuthorize(browser, h.authorizeParams())
	h.updateClient(func(c *domain.OIDCClient) { c.Enabled = false })
	if resp := h.get(browser, bridge); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status=%d location=%s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// Changing allowedGroups or the launch URL changes sign-in and the app menu
// at once.
func TestClientChangesApplyWithoutRestart(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	if apps, _ := h.provider.Apps(ctx, []string{"org-shimin"}); len(apps) != 1 {
		t.Fatalf("apps=%v", apps)
	}
	h.updateClient(func(c *domain.OIDCClient) { c.AllowedGroups = []string{"org-shuno"} })
	if apps, _ := h.provider.Apps(ctx, []string{"org-shimin"}); len(apps) != 0 {
		t.Fatalf("apps after restriction=%v", apps)
	}
	if u := h.authorize(h.newBrowser(), "bob", h.authorizeParams()); u.Query().Get("error") != "access_denied" {
		t.Fatalf("bob redirect=%s", u)
	}
	h.updateClient(func(c *domain.OIDCClient) { c.LaunchURL = ""; c.AllowedGroups = nil })
	if apps, _ := h.provider.Apps(ctx, []string{"org-shuno"}); len(apps) != 0 {
		t.Fatalf("apps without launch URL=%v", apps)
	}
}

// Regenerating the secret rejects the old one at once.
func TestRegeneratedSecretReplacesOldOne(t *testing.T) {
	h := newHarness(t, nil)
	h.updateClient(func(c *domain.OIDCClient) {
		c.SecretHash = "$2a$04$abcdefghijklmnopqrstuuJ0nR1E5m6nJ8Qx4YqkO7bWl8tEcV9yS"
	})
	if status, _ := h.exchange(h.code("alice"), verifier, clientSecret); status == http.StatusOK {
		t.Fatal("old secret accepted")
	}
}
