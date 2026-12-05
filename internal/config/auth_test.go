package config

import "testing"

const testHash = "$2a$10$abcdefghijklmnopqrstuuJ0nR1E5m6nJ8Qx4YqkO7bWl8tEcV9yS"

func validProvider() Auth {
	return Auth{Mode: AuthModeProvider, Provider: &OIDCProvider{
		Issuer: "https://hub.example.lg.jp/hub",
		Clients: []OIDCClient{{
			ID: "hrns", Name: "duckhrns", SecretHash: testHash,
			RedirectURIs:           []string{"https://hub.example.lg.jp/hrns/auth/callback"},
			PostLogoutRedirectURIs: []string{"https://hub.example.lg.jp/hrns/"},
			LaunchURL:              "/hrns/",
			AllowedGroups:          []string{"org-shuno"},
		}},
	}}
}

func TestAuthDefaultsToLocal(t *testing.T) {
	var a Auth
	if err := a.Validate(""); err != nil || a.Mode != AuthModeLocal || a.ProviderEnabled() {
		t.Fatalf("mode=%q err=%v", a.Mode, err)
	}
}

func TestAuthProviderValidation(t *testing.T) {
	a := validProvider()
	if err := a.Validate("/hub"); err != nil {
		t.Fatal(err)
	}
	if a.Provider.ParsedIDTokenTTL().Minutes() != 5 {
		t.Fatalf("default ttl %v", a.Provider.ParsedIDTokenTTL())
	}
	cases := map[string]func(*Auth){
		"unknown mode":         func(a *Auth) { a.Mode = "sso" },
		"missing provider":     func(a *Auth) { a.Provider = nil },
		"issuer path mismatch": func(a *Auth) { a.Provider.Issuer = "https://hub.example.lg.jp/other" },
		"http issuer":          func(a *Auth) { a.Provider.Issuer = "http://hub.example.lg.jp/hub" },
		"issuer query":         func(a *Auth) { a.Provider.Issuer = "https://hub.example.lg.jp/hub?x=1" },
		"ttl too long":         func(a *Auth) { a.Provider.IDTokenTTL = "2h" },
		"no clients":           func(a *Auth) { a.Provider.Clients = nil },
		"bad client id":        func(a *Auth) { a.Provider.Clients[0].ID = "duck hrns" },
		"duplicate client":     func(a *Auth) { a.Provider.Clients = append(a.Provider.Clients, a.Provider.Clients[0]) },
		"plain secret":         func(a *Auth) { a.Provider.Clients[0].SecretHash = "secret" },
		"no redirect":          func(a *Auth) { a.Provider.Clients[0].RedirectURIs = nil },
		"relative redirect":    func(a *Auth) { a.Provider.Clients[0].RedirectURIs = []string{"/hrns/auth/callback"} },
		"fragment redirect":    func(a *Auth) { a.Provider.Clients[0].RedirectURIs = []string{"https://h/cb#x"} },
		"http redirect":        func(a *Auth) { a.Provider.Clients[0].RedirectURIs = []string{"http://h.example/cb"} },
		"bad logout redirect":  func(a *Auth) { a.Provider.Clients[0].PostLogoutRedirectURIs = []string{"javascript:alert(1)"} },
		"protocol-relative":    func(a *Auth) { a.Provider.Clients[0].LaunchURL = "//evil.example/" },
		"bad group":            func(a *Auth) { a.Provider.Clients[0].AllowedGroups = []string{"収納課"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			a := validProvider()
			mutate(&a)
			if err := a.Validate("/hub"); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestAuthProviderAllowsLoopbackHTTPForDevelopment(t *testing.T) {
	a := validProvider()
	a.Provider.Issuer = "http://127.0.0.1:8080/hub"
	a.Provider.Clients[0].RedirectURIs = []string{"http://localhost:9000/callback"}
	if err := a.Validate("/hub"); err != nil {
		t.Fatal(err)
	}
}

func TestAuthClientNameDefaultsToID(t *testing.T) {
	a := validProvider()
	a.Provider.Clients[0].Name = "  "
	if err := a.Validate("/hub"); err != nil || a.Provider.Clients[0].Name != "hrns" {
		t.Fatalf("name=%q err=%v", a.Provider.Clients[0].Name, err)
	}
}
