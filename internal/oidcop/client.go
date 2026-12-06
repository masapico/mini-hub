package oidcop

import (
	"net/url"
	"slices"
	"time"

	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/masapico/minihub/internal/domain"
)

// client is a confidential web application registered from the admin page.
type client struct {
	cfg      domain.OIDCClient
	basePath string
	idTTL    time.Duration
}

func newClient(cfg domain.OIDCClient, basePath string, idTTL time.Duration) *client {
	return &client{cfg: cfg, basePath: basePath, idTTL: idTTL}
}

func (c *client) GetID() string                    { return c.cfg.ID }
func (c *client) RedirectURIs() []string           { return slices.Clone(c.cfg.RedirectURIs) }
func (c *client) PostLogoutRedirectURIs() []string { return slices.Clone(c.cfg.PostLogoutRedirectURIs) }
func (c *client) ApplicationType() op.ApplicationType {
	return op.ApplicationTypeWeb
}
func (c *client) AuthMethod() oidc.AuthMethod { return oidc.AuthMethodBasic }
func (c *client) ResponseTypes() []oidc.ResponseType {
	return []oidc.ResponseType{oidc.ResponseTypeCode}
}
func (c *client) GrantTypes() []oidc.GrantType         { return []oidc.GrantType{oidc.GrantTypeCode} }
func (c *client) AccessTokenType() op.AccessTokenType  { return op.AccessTokenTypeBearer }
func (c *client) IDTokenLifetime() time.Duration       { return c.idTTL }
func (c *client) DevMode() bool                        { return false }
func (c *client) IDTokenUserinfoClaimsAssertion() bool { return true }
func (c *client) ClockSkew() time.Duration             { return 0 }
func (c *client) IsScopeAllowed(scope string) bool     { return scope == ScopeGroups }
func (c *client) RestrictAdditionalIdTokenScopes() func([]string) []string {
	return func(scopes []string) []string { return scopes }
}
func (c *client) RestrictAdditionalAccessTokenScopes() func([]string) []string {
	return func(scopes []string) []string { return scopes }
}

// LoginURL is minihub's bridge between the authorization request and the
// minihub session; see Provider.login.
func (c *client) LoginURL(id string) string {
	return c.basePath + loginPath + "?authRequestID=" + url.QueryEscape(id)
}

// allows reports whether a member of groups may sign in to this client.
func (c *client) allows(groups []string) bool {
	if len(c.cfg.AllowedGroups) == 0 {
		return true
	}
	for _, g := range groups {
		if slices.Contains(c.cfg.AllowedGroups, g) {
			return true
		}
	}
	return false
}
