package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Auth selects how minihub authenticates people and whether it issues
// identities to other applications.
type Auth struct {
	// Mode is "local" (default) or "provider". In provider mode minihub also
	// acts as an OpenID Provider for the registered clients.
	Mode     string        `json:"mode,omitempty"`
	Provider *OIDCProvider `json:"provider,omitempty"`
}

const (
	AuthModeLocal    = "local"
	AuthModeProvider = "provider"
)

type OIDCProvider struct {
	// Issuer is the external URL of minihub, including server.basePath.
	Issuer     string `json:"issuer"`
	IDTokenTTL string `json:"idTokenTTL,omitempty"`
	// LegacyClients holds auth.provider.clients from older configurations.
	// Client applications are registered from the admin page and stored in
	// SQLite; this key is accepted so that such files still load, and ignored.
	LegacyClients json.RawMessage `json:"clients,omitempty"`
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidOIDCClientID reports whether id is a valid client (or group) ID: 1-64
// ASCII letters, digits, '_' or '-', not starting with '_' or '-'.
func ValidOIDCClientID(id string) bool { return idPattern.MatchString(id) }

// HasLegacyClients reports whether the configuration still lists clients
// under auth.provider.clients.
func (p *OIDCProvider) HasLegacyClients() bool {
	if p == nil {
		return false
	}
	raw := strings.TrimSpace(string(p.LegacyClients))
	return raw != "" && raw != "null" && raw != "[]"
}

// ParsedIDTokenTTL returns the ID token lifetime, 5 minutes by default.
func (p *OIDCProvider) ParsedIDTokenTTL() time.Duration {
	if p == nil || p.IDTokenTTL == "" {
		return 5 * time.Minute
	}
	d, err := time.ParseDuration(p.IDTokenTTL)
	if err != nil {
		return 5 * time.Minute
	}
	return d
}

// ProviderEnabled reports whether the OpenID Provider endpoints are served.
func (a Auth) ProviderEnabled() bool { return a.Mode == AuthModeProvider }

// Validate checks the auth section against the final base path (after
// command-line overrides). It is separate from Load for that reason.
func (a *Auth) Validate(basePath string) error {
	if a.Mode == "" {
		a.Mode = AuthModeLocal
	}
	switch a.Mode {
	case AuthModeLocal:
		return nil
	case AuthModeProvider:
	default:
		return fmt.Errorf("auth.mode must be %q or %q", AuthModeLocal, AuthModeProvider)
	}
	p := a.Provider
	if p == nil {
		return errors.New("auth.provider is required when auth.mode is \"provider\"")
	}
	issuer, err := url.Parse(p.Issuer)
	if err != nil || issuer.Host == "" || issuer.RawQuery != "" || issuer.Fragment != "" || issuer.User != nil {
		return errors.New("auth.provider.issuer must be an absolute URL without query, fragment or credentials")
	}
	if issuer.Scheme != "https" && !(issuer.Scheme == "http" && loopbackHost(issuer.Hostname())) {
		return errors.New("auth.provider.issuer must use https (http is allowed only for localhost)")
	}
	if strings.TrimSuffix(issuer.Path, "/") != basePath {
		return fmt.Errorf("auth.provider.issuer path %q must equal server.basePath %q", issuer.Path, basePath)
	}
	p.Issuer = strings.TrimSuffix(p.Issuer, "/")
	if p.IDTokenTTL != "" {
		d, err := time.ParseDuration(p.IDTokenTTL)
		if err != nil || d < time.Minute || d > time.Hour {
			return errors.New("auth.provider.idTokenTTL must be a duration between 1m and 1h")
		}
	}
	return nil
}

// ValidateOIDCRedirectURI checks a redirect or post-logout redirect URI of a
// client application: absolute, without fragment or credentials, https
// (http only for localhost).
func ValidateOIDCRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || strings.Contains(raw, "#") || u.User != nil {
		return fmt.Errorf("%q must be an absolute URL without fragment or credentials", raw)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopbackHost(u.Hostname())) {
		return fmt.Errorf("%q must use https (http is allowed only for localhost)", raw)
	}
	return nil
}

// ValidateOIDCLaunchURL accepts a same-host absolute path ("/hrns/") or an https URL.
func ValidateOIDCLaunchURL(raw string) error {
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") && !strings.Contains(raw, `\`) {
		return nil
	}
	if err := ValidateOIDCRedirectURI(raw); err != nil {
		return fmt.Errorf("%q must be a path starting with '/' or an https URL", raw)
	}
	return nil
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
