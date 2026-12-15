package oidcop_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/auth"
	"github.com/masapico/minihub/internal/config"
	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/httpapi"
	"github.com/masapico/minihub/internal/oidcop"
	"github.com/masapico/minihub/internal/service"
	"github.com/masapico/minihub/internal/storage"
	"github.com/masapico/minihub/internal/storage/storetest"
	"github.com/masapico/minihub/web"
)

const (
	clientID     = "hrns"
	clientSecret = "test-client-secret-value"
	password     = "correct-password"
	verifier     = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJ"
)

type harness struct {
	t        *testing.T
	srv      *httptest.Server
	store    storage.Storage
	provider *oidcop.Provider
	issuer   string
	redirect string
	logout   string
	browser  *http.Client
}

func newHarness(t *testing.T, mutate func(*domain.OIDCClient)) *harness {
	t.Helper()
	ctx := context.Background()
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []domain.User{
		{ID: "alice", Name: "収納 花子", Email: "hanako@example.lg.jp", Groups: []string{"org-shuno", "hrns-admin"}, Role: domain.RoleUser, Enabled: true, PasswordHash: string(hash)},
		{ID: "bob", Name: "市民 太郎", Groups: []string{"org-shimin"}, Role: domain.RoleUser, Enabled: true, PasswordHash: string(hash)},
	} {
		u := u
		if err := store.SaveUser(ctx, &u); err != nil {
			t.Fatal(err)
		}
	}
	secretHash, err := bcrypt.GenerateFromPassword([]byte(clientSecret), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	h := &harness{t: t, srv: srv, store: store, issuer: "http://" + srv.Listener.Addr().String() + "/hub"}
	h.redirect = "http://127.0.0.1:9/hrns/auth/callback"
	h.logout = "http://127.0.0.1:9/hrns/"
	registered := domain.OIDCClient{
		ID: clientID, Name: "duckhrns", SecretHash: string(secretHash), Enabled: true,
		RedirectURIs: []string{h.redirect}, PostLogoutRedirectURIs: []string{h.logout},
		LaunchURL: "/hrns/", Description: "業務データ処理",
	}
	if mutate != nil {
		mutate(&registered)
	}
	if err := store.SaveOIDCClient(ctx, &registered); err != nil {
		t.Fatal(err)
	}
	cfg := config.Auth{Mode: config.AuthModeProvider, Provider: &config.OIDCProvider{Issuer: h.issuer}}
	if err := cfg.Validate("/hub"); err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewManagerWithCookiePath(store, false, time.Hour, "/hub/")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h.provider, err = oidcop.New(ctx, store, sessions, cfg.Provider, "/hub", logger)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.provider.Register(mux)
	mux.Handle("/api/", httpapi.New(service.New(store), sessions, logger))
	mux.Handle("/", web.Handler(sessions, web.Options{BasePath: "/hub", ResolveLoginDestination: h.provider.LoginDestination}))
	srv.Config.Handler = web.Mount("/hub", mux)
	srv.Start()
	t.Cleanup(srv.Close)
	h.browser = h.newBrowser()
	return h
}

func (h *harness) newBrowser() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (h *harness) get(client *http.Client, target string) *http.Response {
	h.t.Helper()
	if strings.HasPrefix(target, "/") {
		target = h.srv.URL + target
	}
	resp, err := client.Get(target)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func location(t *testing.T, resp *http.Response) string {
	t.Helper()
	if resp.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	return resp.Header.Get("Location")
}

// waitForClockTick returns once time.Now() has moved past its value at the
// call, so events before and after it get distinct timestamps even on
// platforms with a coarse clock (Windows).
func waitForClockTick() {
	start := time.Now()
	for !time.Now().After(start) {
		time.Sleep(time.Millisecond)
	}
}

func challenge(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (h *harness) authorizeParams() url.Values {
	return url.Values{
		"client_id": {clientID}, "redirect_uri": {h.redirect}, "response_type": {"code"},
		"scope": {"openid profile email groups"}, "state": {"state-1"}, "nonce": {"nonce-1"},
		"code_challenge": {challenge(verifier)}, "code_challenge_method": {"S256"},
	}
}

func (h *harness) signIn(client *http.Client, userID string) {
	h.t.Helper()
	body, _ := json.Marshal(map[string]string{"userId": userID, "password": password})
	resp, err := client.Post(h.srv.URL+"/hub/api/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("login status %d", resp.StatusCode)
	}
}

// startAuthorize returns the minihub login bridge URL for a new request.
func (h *harness) startAuthorize(client *http.Client, params url.Values) string {
	h.t.Helper()
	loc := location(h.t, h.get(client, "/hub/oidc/authorize?"+params.Encode()))
	if !strings.HasPrefix(loc, "/hub/oidc/login?authRequestID=") {
		h.t.Fatalf("authorize redirected to %q", loc)
	}
	return loc
}

// authorize runs the browser part of the flow for userID and returns the
// final redirect to the client application.
func (h *harness) authorize(client *http.Client, userID string, params url.Values) *url.URL {
	h.t.Helper()
	bridge := h.startAuthorize(client, params)
	loc := location(h.t, h.get(client, bridge))
	if strings.HasPrefix(loc, "/hub/login?next=") {
		next, _ := url.Parse(loc)
		if next.Query().Get("next") != bridge {
			h.t.Fatalf("login next=%q want %q", next.Query().Get("next"), bridge)
		}
		h.signIn(client, userID)
		loc = location(h.t, h.get(client, bridge))
	}
	if strings.HasPrefix(loc, "/hub/oidc/authorize/callback?id=") {
		loc = location(h.t, h.get(client, loc))
	}
	u, err := url.Parse(loc)
	if err != nil {
		h.t.Fatal(err)
	}
	return u
}

func (h *harness) code(userID string) string {
	h.t.Helper()
	u := h.authorize(h.browser, userID, h.authorizeParams())
	if got := u.Scheme + "://" + u.Host + u.Path; got != h.redirect || u.Query().Get("state") != "state-1" || u.Query().Get("code") == "" {
		h.t.Fatalf("callback=%s", u)
	}
	return u.Query().Get("code")
}

func (h *harness) exchange(code, codeVerifier, secret string) (int, map[string]any) {
	h.t.Helper()
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {h.redirect}, "code_verifier": {codeVerifier}}
	req, _ := http.NewRequest(http.MethodPost, h.issuer+"/oidc/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(clientID, secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func (h *harness) verify(idToken string) *oidc.IDTokenClaims {
	h.t.Helper()
	v := rp.NewIDTokenVerifier(h.issuer, clientID, rp.NewRemoteKeySet(http.DefaultClient, h.issuer+"/oidc/keys"))
	v.Nonce = func(context.Context) string { return "nonce-1" }
	claims, err := rp.VerifyIDToken[*oidc.IDTokenClaims](context.Background(), idToken, v)
	if err != nil {
		h.t.Fatal(err)
	}
	return claims
}

func TestDiscoveryAndKeys(t *testing.T) {
	h := newHarness(t, nil)
	var doc map[string]any
	resp := h.get(http.DefaultClient, "/hub/.well-known/openid-configuration")
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if doc["issuer"] != h.issuer || doc["authorization_endpoint"] != h.issuer+"/oidc/authorize" || doc["jwks_uri"] != h.issuer+"/oidc/keys" || doc["end_session_endpoint"] != h.issuer+"/oidc/end_session" {
		t.Fatalf("discovery=%v", doc)
	}
	if methods, _ := doc["code_challenge_methods_supported"].([]any); len(methods) != 1 || methods[0] != "S256" {
		t.Fatalf("code challenge methods=%v", doc["code_challenge_methods_supported"])
	}
	var jwks struct {
		Keys []struct{ Kid, Alg, Use, Crv string } `json:"keys"`
	}
	if err := json.NewDecoder(h.get(http.DefaultClient, "/hub/oidc/keys").Body).Decode(&jwks); err != nil {
		t.Fatal(err)
	}
	if len(jwks.Keys) != 1 || jwks.Keys[0].Alg != "ES256" || jwks.Keys[0].Kid == "" || jwks.Keys[0].Crv != "P-256" {
		t.Fatalf("jwks=%+v", jwks)
	}
	// The key is stored in SQLite and reused by the next process.
	again, err := oidcop.New(context.Background(), h.store, nil, &config.OIDCProvider{Issuer: h.issuer}, "/hub", nil)
	if err != nil || again == nil {
		t.Fatal(err)
	}
	keys, err := h.store.ListOIDCKeys(context.Background())
	if err != nil || len(keys) != 1 || keys[0].ID != jwks.Keys[0].Kid {
		t.Fatalf("stored keys=%v err=%v", keys, err)
	}
}

func TestCodeFlowIssuesVerifiedTokens(t *testing.T) {
	h := newHarness(t, nil)
	status, body := h.exchange(h.code("alice"), verifier, clientSecret)
	if status != http.StatusOK || body["refresh_token"] != nil {
		t.Fatalf("status=%d body=%v", status, body)
	}
	claims := h.verify(body["id_token"].(string))
	if claims.Subject != "alice" || claims.PreferredUsername != "alice" || claims.Name != "収納 花子" || claims.Email != "hanako@example.lg.jp" || claims.AuthTime == 0 {
		t.Fatalf("claims=%+v", claims)
	}
	if groups, _ := claims.Claims["groups"].([]any); len(groups) != 2 || groups[0] != "org-shuno" {
		t.Fatalf("groups=%v", claims.Claims["groups"])
	}
	if claims.Claims["email_verified"] != false {
		t.Fatalf("email_verified=%v", claims.Claims["email_verified"])
	}
	req, _ := http.NewRequest(http.MethodGet, h.issuer+"/oidc/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+body["access_token"].(string))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var info map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || info["sub"] != "alice" || info["email"] != "hanako@example.lg.jp" || info["groups"] == nil {
		t.Fatalf("userinfo=%v err=%v", info, err)
	}
}

func TestUserWithoutEmailSignsIn(t *testing.T) {
	h := newHarness(t, nil)
	status, body := h.exchange(h.code("bob"), verifier, clientSecret)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%v", status, body)
	}
	claims := h.verify(body["id_token"].(string))
	if claims.Subject != "bob" || claims.Email != "" || claims.Claims["email"] != nil || claims.Claims["email_verified"] != nil {
		t.Fatalf("claims=%+v extra=%v", claims, claims.Claims)
	}
}

func TestCodeIsSingleUseAndBoundToVerifierAndSecret(t *testing.T) {
	h := newHarness(t, nil)
	code := h.code("alice")
	if status, body := h.exchange(code, "wrong-verifier-wrong-verifier-wrong-verifier", clientSecret); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier: %d %v", status, body)
	}
	// A failed attempt consumes the code.
	if status, _ := h.exchange(code, verifier, clientSecret); status != http.StatusBadRequest {
		t.Fatalf("code reused after failure: %d", status)
	}
	code = h.code("alice")
	if status, body := h.exchange(code, verifier, "wrong-secret"); status == http.StatusOK {
		t.Fatalf("wrong secret accepted: %v", body)
	}
	code = h.code("alice")
	if status, _ := h.exchange(code, verifier, clientSecret); status != http.StatusOK {
		t.Fatalf("first exchange: %d", status)
	}
	if status, body := h.exchange(code, verifier, clientSecret); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Fatalf("second exchange: %d %v", status, body)
	}
}

func TestPKCEIsRequired(t *testing.T) {
	h := newHarness(t, nil)
	for name, mutate := range map[string]func(url.Values){
		"missing": func(v url.Values) { v.Del("code_challenge"); v.Del("code_challenge_method") },
		"plain":   func(v url.Values) { v.Set("code_challenge", verifier); v.Set("code_challenge_method", "plain") },
	} {
		t.Run(name, func(t *testing.T) {
			params := h.authorizeParams()
			mutate(params)
			loc, err := url.Parse(location(t, h.get(h.browser, "/hub/oidc/authorize?"+params.Encode())))
			if err != nil || !strings.HasPrefix(loc.String(), h.redirect) || loc.Query().Get("error") != "invalid_request" {
				t.Fatalf("redirect=%s", loc)
			}
		})
	}
}

func TestUnregisteredRedirectURIIsNotFollowed(t *testing.T) {
	h := newHarness(t, nil)
	for _, redirect := range []string{"https://evil.example/cb", h.redirect + "/extra", h.redirect + "?x=1"} {
		params := h.authorizeParams()
		params.Set("redirect_uri", redirect)
		resp := h.get(h.browser, "/hub/oidc/authorize?"+params.Encode())
		if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther {
			t.Fatalf("redirected to %q for %q", resp.Header.Get("Location"), redirect)
		}
	}
	params := h.authorizeParams()
	params.Set("client_id", "unknown")
	if resp := h.get(h.browser, "/hub/oidc/authorize?"+params.Encode()); resp.StatusCode == http.StatusFound {
		t.Fatalf("unknown client redirected to %q", resp.Header.Get("Location"))
	}
}

func TestPromptNoneWithoutSession(t *testing.T) {
	h := newHarness(t, nil)
	params := h.authorizeParams()
	params.Set("prompt", "none")
	u := h.authorize(h.browser, "alice", params)
	if u.Query().Get("error") != "login_required" || u.Query().Get("state") != "state-1" {
		t.Fatalf("redirect=%s", u)
	}
}

func TestSignedInPersonContinuesWithoutPassword(t *testing.T) {
	h := newHarness(t, nil)
	h.signIn(h.browser, "alice")
	bridge := h.startAuthorize(h.browser, h.authorizeParams())
	if loc := location(t, h.get(h.browser, bridge)); !strings.HasPrefix(loc, "/hub/oidc/authorize/callback?id=") {
		t.Fatalf("signed-in person sent to %q", loc)
	}
}

func TestPromptLoginAsksForPasswordAgain(t *testing.T) {
	h := newHarness(t, nil)
	h.signIn(h.browser, "alice")
	// The existing session must be strictly older than the request.
	waitForClockTick()
	params := h.authorizeParams()
	params.Set("prompt", "login")
	bridge := h.startAuthorize(h.browser, params)
	loc := location(t, h.get(h.browser, bridge))
	if !strings.HasPrefix(loc, "/hub/login?next=") {
		t.Fatalf("prompt=login continued to %q", loc)
	}
	// The login page is shown although a session exists, and names the client.
	page := h.get(h.browser, loc)
	html, _ := io.ReadAll(page.Body)
	if page.StatusCode != http.StatusOK || !strings.Contains(string(html), "ログイン後、<strong>duckhrns</strong> に移動します") {
		t.Fatalf("login page status=%d", page.StatusCode)
	}
	waitForClockTick()
	h.signIn(h.browser, "alice")
	if loc := location(t, h.get(h.browser, bridge)); !strings.HasPrefix(loc, "/hub/oidc/authorize/callback?id=") {
		t.Fatalf("after fresh login: %q", loc)
	}
}

func TestLoginDestination(t *testing.T) {
	h := newHarness(t, nil)
	bridge := h.startAuthorize(h.newBrowser(), h.authorizeParams())
	if got := h.provider.LoginDestination(bridge); got != "duckhrns" {
		t.Fatalf("destination=%q", got)
	}
	for _, next := range []string{"", "/hub/", "/hub/oidc/login?authRequestID=0123456789abcdef0123456789abcdef", bridge + "&x=1", "https://evil.example" + bridge, "/other" + bridge} {
		if got := h.provider.LoginDestination(next); got != "" {
			t.Fatalf("destination for %q = %q", next, got)
		}
	}
	page := h.get(h.newBrowser(), "/hub/login?next="+url.QueryEscape("/hub/oidc/login?authRequestID=0123456789abcdef0123456789abcdef"))
	html, _ := io.ReadAll(page.Body)
	if strings.Contains(string(html), "に移動します") {
		t.Fatal("unknown request shows a destination")
	}
}

func TestAllowedGroupsLimitSignInAndApps(t *testing.T) {
	h := newHarness(t, func(c *domain.OIDCClient) { c.AllowedGroups = []string{"org-shuno"} })
	if status, _ := h.exchange(h.code("alice"), verifier, clientSecret); status != http.StatusOK {
		t.Fatalf("allowed user status=%d", status)
	}
	u := h.authorize(h.newBrowser(), "bob", h.authorizeParams())
	if u.Query().Get("error") != "access_denied" {
		t.Fatalf("bob redirect=%s", u)
	}
	if apps, _ := h.provider.Apps(context.Background(), []string{"org-shuno"}); len(apps) != 1 || apps[0].Name != "duckhrns" || apps[0].URL != "/hrns/" {
		t.Fatalf("apps=%v", apps)
	}
	if apps, _ := h.provider.Apps(context.Background(), []string{"org-shimin"}); len(apps) != 0 {
		t.Fatalf("apps for bob=%v", apps)
	}
}

func TestRoleAssignedToGroupAllowsSignInAndAddsClaim(t *testing.T) {
	h := newHarness(t, func(c *domain.OIDCClient) { c.AllowedGroups = []string{"app-hrns"} })
	ctx := context.Background()
	for _, g := range []domain.Group{
		{Version: domain.Version, ID: "org-shimin", Name: "市民課"},
		{Version: domain.Version, ID: "app-hrns", Name: "HRNS", Kind: domain.GroupRole, Groups: []string{"org-shimin"}},
	} {
		if err := h.store.SaveGroup(ctx, &g); err != nil {
			t.Fatal(err)
		}
	}
	// bob holds app-hrns only through org-shimin.
	status, body := h.exchange(h.code("bob"), verifier, clientSecret)
	if status != http.StatusOK {
		t.Fatalf("bob status=%d body=%v", status, body)
	}
	claims := h.verify(body["id_token"].(string))
	if groups, _ := claims.Claims["groups"].([]any); len(groups) != 2 || groups[0] != "org-shimin" || groups[1] != "app-hrns" {
		t.Fatalf("groups=%v", claims.Claims["groups"])
	}
	if u := h.authorize(h.newBrowser(), "alice", h.authorizeParams()); u.Query().Get("error") != "access_denied" {
		t.Fatalf("alice redirect=%s", u)
	}
	role, err := h.store.GetGroup(ctx, "app-hrns")
	if err != nil {
		t.Fatal(err)
	}
	role.Groups = nil
	if err := h.store.SaveGroup(ctx, role); err != nil {
		t.Fatal(err)
	}
	if u := h.authorize(h.newBrowser(), "bob", h.authorizeParams()); u.Query().Get("error") != "access_denied" {
		t.Fatalf("bob after unassignment redirect=%s", u)
	}
}

func TestDisabledUserAndChangedPasswordNeedLogin(t *testing.T) {
	h := newHarness(t, nil)
	h.signIn(h.browser, "alice")
	user, err := h.store.GetUser(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	user.AuthGeneration++
	if err := h.store.SaveUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	bridge := h.startAuthorize(h.browser, h.authorizeParams())
	if loc := location(t, h.get(h.browser, bridge)); !strings.HasPrefix(loc, "/hub/login?next=") {
		t.Fatalf("stale session continued to %q", loc)
	}
	h.signIn(h.browser, "alice")
	user, _ = h.store.GetUser(context.Background(), "alice")
	user.Enabled = false
	if err := h.store.SaveUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if loc := location(t, h.get(h.browser, bridge)); !strings.HasPrefix(loc, "/hub/login?next=") {
		t.Fatalf("disabled user continued to %q", loc)
	}
}

func TestEndSession(t *testing.T) {
	h := newHarness(t, nil)
	_, body := h.exchange(h.code("alice"), verifier, clientSecret)
	idToken := body["id_token"].(string)
	if resp := h.get(h.browser, "/hub/oidc/end_session?"+url.Values{"post_logout_redirect_uri": {h.logout}, "client_id": {clientID}}.Encode()); resp.StatusCode == http.StatusFound {
		t.Fatalf("logout without id_token_hint redirected to %q", resp.Header.Get("Location"))
	}
	if resp := h.get(h.browser, "/hub/oidc/end_session?"+url.Values{"id_token_hint": {idToken}, "post_logout_redirect_uri": {"https://evil.example/"}}.Encode()); resp.StatusCode == http.StatusFound {
		t.Fatalf("unregistered logout redirect followed: %q", resp.Header.Get("Location"))
	}
	if me := h.get(h.browser, "/hub/api/me"); me.StatusCode != http.StatusOK {
		t.Fatalf("session lost before logout: %d", me.StatusCode)
	}
	loc := location(t, h.get(h.browser, "/hub/oidc/end_session?"+url.Values{"id_token_hint": {idToken}, "post_logout_redirect_uri": {h.logout}, "state": {"s"}}.Encode()))
	if loc != h.logout+"?state=s" {
		t.Fatalf("logout redirect=%q", loc)
	}
	if me := h.get(h.browser, "/hub/api/me"); me.StatusCode != http.StatusUnauthorized {
		t.Fatalf("minihub session survived logout: %d", me.StatusCode)
	}
}

func TestLoginBridgeRejectsUnknownRequests(t *testing.T) {
	h := newHarness(t, nil)
	for _, id := range []string{"", "x", "0123456789abcdef0123456789abcdef"} {
		resp := h.get(h.browser, "/hub/oidc/login?authRequestID="+url.QueryEscape(id))
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("id %q status=%d", id, resp.StatusCode)
		}
	}
}
