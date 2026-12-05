package config

import (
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
	Issuer     string       `json:"issuer"`
	IDTokenTTL string       `json:"idTokenTTL,omitempty"`
	Clients    []OIDCClient `json:"clients"`
}

type OIDCClient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// SecretHash is a bcrypt hash; `minihub oidc-client-secret` prints one.
	SecretHash             string   `json:"secretHash"`
	RedirectURIs           []string `json:"redirectUris"`
	PostLogoutRedirectURIs []string `json:"postLogoutRedirectUris,omitempty"`
	// LaunchURL is opened from the "アプリ" menu. Empty hides the client.
	LaunchURL   string `json:"launchUrl,omitempty"`
	Description string `json:"description,omitempty"`
	// AllowedGroups limits sign-in to members of these groups. Empty allows everyone.
	AllowedGroups []string `json:"allowedGroups,omitempty"`
}

var (
	clientIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	bcryptHashPattern = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
)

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
	if len(p.Clients) == 0 {
		return errors.New("auth.provider.clients must register at least one client")
	}
	seen := map[string]bool{}
	for i := range p.Clients {
		c := &p.Clients[i]
		field := fmt.Sprintf("auth.provider.clients[%d]", i)
		if !clientIDPattern.MatchString(c.ID) {
			return fmt.Errorf("%s.id must be 1-64 ASCII letters, digits, '_' or '-'", field)
		}
		if seen[c.ID] {
			return fmt.Errorf("%s.id %q is duplicated", field, c.ID)
		}
		seen[c.ID] = true
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" {
			c.Name = c.ID
		}
		if !bcryptHashPattern.MatchString(c.SecretHash) {
			return fmt.Errorf("%s.secretHash must be a bcrypt hash (generate one with `minihub oidc-client-secret`)", field)
		}
		if len(c.RedirectURIs) == 0 {
			return fmt.Errorf("%s.redirectUris must not be empty", field)
		}
		for _, raw := range c.RedirectURIs {
			if err := validateRedirectURI(raw); err != nil {
				return fmt.Errorf("%s.redirectUris: %w", field, err)
			}
		}
		for _, raw := range c.PostLogoutRedirectURIs {
			if err := validateRedirectURI(raw); err != nil {
				return fmt.Errorf("%s.postLogoutRedirectUris: %w", field, err)
			}
		}
		if c.LaunchURL != "" {
			if err := validateLaunchURL(c.LaunchURL); err != nil {
				return fmt.Errorf("%s.launchUrl: %w", field, err)
			}
		}
		for _, group := range c.AllowedGroups {
			if !clientIDPattern.MatchString(group) {
				return fmt.Errorf("%s.allowedGroups: %q is not a valid group ID", field, group)
			}
		}
	}
	return nil
}

func validateRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || strings.Contains(raw, "#") || u.User != nil {
		return fmt.Errorf("%q must be an absolute URL without fragment or credentials", raw)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopbackHost(u.Hostname())) {
		return fmt.Errorf("%q must use https (http is allowed only for localhost)", raw)
	}
	return nil
}

// validateLaunchURL accepts a same-host absolute path ("/hrns/") or an https URL.
func validateLaunchURL(raw string) error {
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") && !strings.Contains(raw, `\`) {
		return nil
	}
	if err := validateRedirectURI(raw); err != nil {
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
