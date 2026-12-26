package configs

import "testing"

func TestOIDCConfigurationAndOrigins(t *testing.T) {
	cfg := (OIDCConfig{
		Enabled: true, Issuer: "https://id.example.org/realm", ClientID: "console",
		RedirectURL:     "https://console.example.org/login/oidc/callback",
		EndpointOrigins: []string{"https://login.example.org"},
	}).Defaults()
	if !cfg.Valid("fixture-identity-provider-credential") || cfg.Valid("") || cfg.SessionMinutes != 15 {
		t.Fatal("unexpected client requirements")
	}
	if !cfg.AllowsEndpoint("https://id.example.org/realm/token") || !cfg.AllowsEndpoint("https://login.example.org/authorize") {
		t.Fatal("trusted endpoints rejected")
	}
	for _, bad := range []string{"https://login.example.org:444/a", "https://login.example.org.other.invalid/a", "https://id.example.org@other.invalid/x", "https://id.example.org/a#id", "http://id.example.org/a", "file:///tmp/a", "/token"} {
		if cfg.AllowsEndpoint(bad) {
			t.Errorf("accepted untrusted endpoint %q", bad)
		}
	}
	cfg.PublicClient = true
	cfg.RedirectURL = "http://127.0.0.1:8888/login/oidc/callback"
	if !cfg.Valid("") {
		t.Fatal("loopback callback must work")
	}
	for _, change := range []func(*OIDCConfig){
		func(c *OIDCConfig) { c.Issuer = "http://127.0.0.1" },
		func(c *OIDCConfig) { c.Issuer = "https://id.example.org/realm?user=1" },
		func(c *OIDCConfig) { c.RedirectURL = "http://console.example.org/login/oidc/callback" },
		func(c *OIDCConfig) { c.RedirectURL = "https://console.example.org/login/oidc/callback?next=/admin" },
		func(c *OIDCConfig) { c.RedirectURL = "https://console.example.org/login/oauth/callback" },
		func(c *OIDCConfig) { c.EndpointOrigins = []string{"https://login.example.org/unexpected"} },
		func(c *OIDCConfig) { c.Scopes = []string{"profile"} },
		func(c *OIDCConfig) { c.Scopes = []string{"openid", "offline_access"} },
		func(c *OIDCConfig) { c.SessionMinutes = 61 },
		func(c *OIDCConfig) { c.GroupsClaim = "" },
	} {
		test := cfg
		change(&test)
		if test.Valid("") {
			t.Errorf("accepted invalid config %+v", test)
		}
	}
}
