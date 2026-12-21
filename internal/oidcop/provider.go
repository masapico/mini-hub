// Package oidcop makes minihub an OpenID Provider for the organization's own
// web applications (for example mini-aigw and duckhrns). The protocol is
// handled by github.com/zitadel/oidc; this package adapts it to minihub's
// users, groups, sessions and SQLite storage.
//
// Only the authorization code flow with PKCE (S256) for confidential clients
// registered from the admin page (stored in SQLite) is supported. There are no refresh tokens,
// consent screens, dynamic registration or implicit flow.
package oidcop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/masapico/minihub/internal/auth"
	"github.com/masapico/minihub/internal/config"
	"github.com/masapico/minihub/internal/storage"
)

const (
	loginPath    = "/oidc/login"
	callbackPath = "/oidc/authorize/callback"
)

var authRequestIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Sessions is the part of auth.Manager the provider needs: it reuses the
// minihub browser session instead of keeping its own.
type Sessions interface {
	Session(*http.Request) (auth.SessionInfo, error)
	Logout(http.ResponseWriter, *http.Request) error
}

type Provider struct {
	op       *op.Provider
	storage  *opStorage
	sessions Sessions
	basePath string
	logger   *slog.Logger
}

// New loads or creates the signing key and builds the provider.
func New(ctx context.Context, store storage.Storage, sessions Sessions, cfg *config.OIDCProvider, basePath string, logger *slog.Logger) (*Provider, error) {
	if cfg == nil {
		return nil, errors.New("OIDC provider configuration is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s, err := newStorage(ctx, store, cfg, basePath, logger)
	if err != nil {
		return nil, err
	}
	p := &Provider{storage: s, sessions: sessions, basePath: basePath, logger: logger}
	var cryptoKey [32]byte
	if _, err := rand.Read(cryptoKey[:]); err != nil {
		return nil, err
	}
	opConfig := &op.Config{
		CryptoKey:                cryptoKey,
		DefaultLogoutRedirectURI: cfg.Issuer + "/login",
		CodeMethodS256:           true,
		AuthMethodPost:           true,
		SupportedScopes:          []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeEmail, ScopeGroups},
		SupportedClaims:          []string{"sub", "aud", "exp", "iat", "iss", "auth_time", "nonce", "amr", "azp", "at_hash", "c_hash", "name", "preferred_username", "email", "email_verified", "groups"},
	}
	options := []op.Option{
		op.WithCustomEndpoints(
			op.NewEndpoint("oidc/authorize"),
			op.NewEndpoint("oidc/token"),
			op.NewEndpoint("oidc/userinfo"),
			op.NewEndpoint("oidc/revoke"),
			op.NewEndpoint("oidc/end_session"),
			op.NewEndpoint("oidc/keys"),
		),
		op.WithCustomIntrospectionEndpoint(op.NewEndpoint("oidc/introspect")),
		op.WithCustomDeviceAuthorizationEndpoint(op.NewEndpoint("oidc/device_authorization")),
		op.WithHttpInterceptors(withHTTPExchange),
	}
	if strings.HasPrefix(cfg.Issuer, "http://") {
		// config.Auth.Validate allows plain HTTP only for loopback hosts.
		options = append(options, op.WithAllowInsecure())
	}
	provider, err := op.NewProvider(opConfig, &endSessionStorage{opStorage: s, provider: p}, op.StaticIssuer(cfg.Issuer), options...)
	if err != nil {
		return nil, fmt.Errorf("create OIDC provider: %w", err)
	}
	p.op = provider
	return p, nil
}

// Register adds the provider routes to the mux that web.Mount serves below
// the base path.
func (p *Provider) Register(mux *http.ServeMux) {
	mux.Handle(oidc.DiscoveryEndpoint, p.op)
	mux.HandleFunc(loginPath, p.login)
	mux.Handle("/oidc/", p.op)
}

// login connects an authorization request to the minihub session. Signed-in
// people continue at once; others go through the minihub login page and come
// back here.
func (p *Provider) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	id := r.URL.Query().Get("authRequestID")
	req, ok := p.storage.request(id)
	if !authRequestIDPattern.MatchString(id) || !ok {
		p.errorPage(w, http.StatusBadRequest, "ログインの受付が期限切れになったか、見つかりません。利用するアプリの画面から、もう一度開いてください。")
		return
	}
	c, err := p.storage.client(r.Context(), req.GetClientID())
	if err != nil {
		// The client was deleted or disabled after the request started.
		_ = p.storage.DeleteAuthRequest(r.Context(), req.ID)
		p.errorPage(w, http.StatusBadRequest, "このアプリは現在ログイン連携が無効になっています。管理者に連絡してください。")
		return
	}
	promptNone := slices.Contains(req.Request.Prompt, oidc.PromptNone)
	promptLogin := slices.Contains(req.Request.Prompt, oidc.PromptLogin)
	if promptNone && promptLogin {
		p.fail(w, r, req, oidc.ErrInvalidRequest().WithDescription("prompt=none and prompt=login cannot be combined"))
		return
	}
	info, err := p.sessions.Session(r)
	needLogin := err != nil
	if err == nil && promptLogin && info.AuthTime.Before(req.CreatedAt) {
		needLogin = true
	}
	if err == nil && req.Request.MaxAge != nil && info.AuthTime.Before(req.CreatedAt) &&
		time.Since(info.AuthTime) > time.Duration(*req.Request.MaxAge)*time.Second {
		needLogin = true
	}
	if needLogin {
		if promptNone {
			p.fail(w, r, req, oidc.ErrLoginRequired())
			return
		}
		next := p.basePath + loginPath + "?authRequestID=" + id
		http.Redirect(w, r, p.basePath+"/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}
	user, err := p.storage.activeUser(r.Context(), info.UserID)
	if err != nil {
		p.fail(w, r, req, err)
		return
	}
	if !c.allows(user.Groups) {
		p.logger.Warn("audit: oidc sign-in denied", "clientId", c.GetID(), "userId", user.ID, "reason", "not in allowedGroups")
		p.fail(w, r, req, oidc.ErrAccessDenied().WithDescription("the user is not allowed to use this application"))
		return
	}
	if err := p.storage.completeLogin(id, user.ID, info.AuthTime); err != nil {
		p.errorPage(w, http.StatusBadRequest, "このログインの受付はすでに使われています。利用するアプリの画面から、もう一度開いてください。")
		return
	}
	http.Redirect(w, r, p.basePath+callbackPath+"?id="+url.QueryEscape(id), http.StatusFound)
}

// fail returns an OAuth error to the client's registered redirect URI.
func (p *Provider) fail(w http.ResponseWriter, r *http.Request, req authRequest, err error) {
	_ = p.storage.DeleteAuthRequest(r.Context(), req.ID)
	op.AuthRequestError(w, r, req, err, p.op)
}

var errorTemplate = template.Must(template.New("error").Parse(`<!doctype html><html lang="ja"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>ログインできません</title></head><body><main style="max-width:40rem;margin:4rem auto;font-family:sans-serif;line-height:1.7"><h1 style="font-size:1.25rem">ログインできません</h1><p>{{.Message}}</p><p><a href="{{.Home}}">ワークスペースに戻る</a></p></main></body></html>`))

func (p *Provider) errorPage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'self'; form-action 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = errorTemplate.Execute(w, struct{ Message, Home string }{message, p.basePath + "/"})
}

// LoginDestination returns the display name of the client application when
// next continues a pending authorization request, so the login page can say
// where the person goes after signing in. It returns "" otherwise.
func (p *Provider) LoginDestination(next string) string {
	u, err := url.Parse(next)
	if err != nil || u.Host != "" || u.Scheme != "" || u.Path != p.basePath+loginPath {
		return ""
	}
	q := u.Query()
	id := q.Get("authRequestID")
	if len(q) != 1 || !authRequestIDPattern.MatchString(id) {
		return ""
	}
	req, ok := p.storage.request(id)
	if !ok {
		return ""
	}
	c, err := p.storage.client(context.Background(), req.GetClientID())
	if err != nil {
		return ""
	}
	return c.cfg.Name
}

// App is a client application offered in the minihub "アプリ" menu.
type App struct {
	ID, Name, Description, URL string
}

// Apps returns, ordered by name, the enabled clients with a launchUrl that a
// member of groups may sign in to.
func (p *Provider) Apps(ctx context.Context, groups []string) ([]App, error) {
	clients, err := p.storage.clients(ctx)
	if err != nil {
		return nil, err
	}
	var apps []App
	for _, c := range clients {
		if c.cfg.LaunchURL != "" && c.allows(groups) {
			apps = append(apps, App{ID: c.cfg.ID, Name: c.cfg.Name, Description: c.cfg.Description, URL: c.cfg.LaunchURL})
		}
	}
	return apps, nil
}

type httpExchangeKey struct{}

type httpExchange struct {
	w http.ResponseWriter
	r *http.Request
}

// withHTTPExchange lets end_session reach the browser's minihub cookie, which
// the library's storage callback does not receive.
func withHTTPExchange(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), httpExchangeKey{}, httpExchange{w: w, r: r})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// endSessionStorage adds RP-Initiated Logout to opStorage.
type endSessionStorage struct {
	*opStorage
	provider *Provider
}

// TerminateSessionFromRequest requires id_token_hint and signs the browser
// out of minihub when its session belongs to the same person. Sessions of
// other client applications end when their own cookies expire.
func (s *endSessionStorage) TerminateSessionFromRequest(ctx context.Context, req *op.EndSessionRequest) (string, error) {
	if req.IDTokenHintClaims == nil || req.UserID == "" {
		return "", oidc.ErrInvalidRequest().WithDescription("id_token_hint is required")
	}
	if exchange, ok := ctx.Value(httpExchangeKey{}).(httpExchange); ok {
		if info, err := s.provider.sessions.Session(exchange.r); err == nil && info.UserID == req.UserID {
			if err := s.provider.sessions.Logout(exchange.w, exchange.r); err != nil {
				return "", err
			}
			s.logger.Info("audit: logout", "actorId", req.UserID, "clientId", req.ClientID)
		}
	}
	return req.RedirectURI, nil
}

var _ op.CanTerminateSessionFromRequest = (*endSessionStorage)(nil)
