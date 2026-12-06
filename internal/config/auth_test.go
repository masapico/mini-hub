package config

import (
	"os"
	"path/filepath"
	"testing"
)

func validProvider() Auth {
	return Auth{Mode: AuthModeProvider, Provider: &OIDCProvider{Issuer: "https://hub.example.lg.jp/hub"}}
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
	if err := a.Validate("/hub"); err != nil {
		t.Fatal(err)
	}
}

func TestOIDCClientURLValidation(t *testing.T) {
	for _, ok := range []string{"https://hub.example.lg.jp/hrns/auth/callback", "http://localhost:9000/callback", "http://127.0.0.1/cb"} {
		if err := ValidateOIDCRedirectURI(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"/hrns/auth/callback", "https://h/cb#x", "http://h.example/cb", "javascript:alert(1)", "https://user:pw@h.example/cb"} {
		if err := ValidateOIDCRedirectURI(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for _, ok := range []string{"/hrns/", "https://apps.example.lg.jp/"} {
		if err := ValidateOIDCLaunchURL(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"//evil.example/", `/\evil`, "javascript:alert(1)", "http://h.example/"} {
		if err := ValidateOIDCLaunchURL(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for id, want := range map[string]bool{"hrns": true, "org_shuno-1": true, "duck hrns": false, "収納課": false, "-x": false, "": false} {
		if ValidOIDCClientID(id) != want {
			t.Errorf("ValidOIDCClientID(%q) != %v", id, want)
		}
	}
}

// Configuration files written for earlier versions list clients under
// auth.provider.clients. They must still load; the clients are ignored.
func TestLegacyClientsAreAcceptedAndIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "minihub.json")
	body := `{"version":1,"auth":{"mode":"provider","provider":{"issuer":"https://hub.example.lg.jp","clients":[{"id":"hrns","secretHash":"x","redirectUris":["https://h/cb"]}]}}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Auth.Validate(""); err != nil {
		t.Fatal(err)
	}
	if !cfg.Auth.Provider.HasLegacyClients() {
		t.Fatal("legacy clients not detected")
	}
	if (&OIDCProvider{}).HasLegacyClients() || (&OIDCProvider{LegacyClients: []byte("[]")}).HasLegacyClients() {
		t.Fatal("empty clients reported as legacy clients")
	}
}
