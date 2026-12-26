package configs

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

// OIDC trusts an issuer selected by the operator. Client secrets are supplied
// by the process environment and are never serialized in settings responses.
type OIDCConfig struct {
	Enabled         bool     `yaml:"enabled" json:"enabled"`
	Name            string   `yaml:"name" json:"name"`
	Issuer          string   `yaml:"issuer" json:"issuer"`
	ClientID        string   `yaml:"client_id" json:"clientId"`
	RedirectURL     string   `yaml:"redirect_url" json:"redirectUrl"`
	GroupsClaim     string   `yaml:"groups_claim" json:"groupsClaim"`
	Scopes          []string `yaml:"scopes,omitempty" json:"scopes"`
	EndpointOrigins []string `yaml:"endpoint_origins,omitempty" json:"endpointOrigins"`
	SessionMinutes  int      `yaml:"session_minutes" json:"sessionMinutes"`
	PublicClient    bool     `yaml:"public_client,omitempty" json:"publicClient"`
}

func (c OIDCConfig) Defaults() OIDCConfig {
	if c.Name == "" {
		c.Name = "OpenID Connect"
	}
	if c.GroupsClaim == "" {
		c.GroupsClaim = "groups"
	}
	if len(c.Scopes) == 0 {
		c.Scopes = []string{"openid", "profile", "groups"}
	}
	if c.SessionMinutes == 0 {
		c.SessionMinutes = 15
	}
	return c
}

func oidcURL(raw string, loopback bool) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(raw, "\\# \r\n\t") {
		return nil, false
	}
	local := loopback && u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
	return u, local || u.Scheme == "https"
}

var oidcClaimName = regexp.MustCompile(`^[a-zA-Z0-9_.:/-]{1,256}$`)

func (c OIDCConfig) Valid(secret string) bool {
	issuer, ok := oidcURL(c.Issuer, false)
	callback, cb := oidcURL(c.RedirectURL, true)
	if !ok || !cb || issuer.RawQuery != "" || issuer.ForceQuery || callback.RawQuery != "" || callback.ForceQuery ||
		callback.EscapedPath() != "/login/oidc/callback" || c.ClientID == "" || len(c.ClientID) > 512 || len(c.Name) > 100 ||
		(!c.PublicClient && (strings.TrimSpace(secret) == "" || looksLikePlaceholderSecret(secret))) ||
		c.SessionMinutes < 1 || c.SessionMinutes > 60 || !oidcClaimName.MatchString(c.GroupsClaim) || len(c.Scopes) > 16 {
		return false
	}
	for _, origin := range c.EndpointOrigins {
		u, valid := oidcURL(origin, false)
		if !valid || u.Path != "" || u.RawQuery != "" || u.ForceQuery {
			return false
		}
	}
	openid := false
	for _, scope := range c.Scopes {
		if !oidcClaimName.MatchString(scope) || scope == "offline_access" {
			return false
		}
		if scope == "openid" {
			openid = true
		}
	}
	return openid
}

func (c OIDCConfig) AllowsEndpoint(raw string) bool {
	u, ok := oidcURL(raw, false)
	issuer, valid := oidcURL(c.Issuer, false)
	if !ok || !valid {
		return false
	}
	if strings.EqualFold(u.Host, issuer.Host) {
		return true
	}
	for _, origin := range c.EndpointOrigins {
		if strings.EqualFold(u.Scheme+"://"+u.Host, origin) {
			return true
		}
	}
	return false
}
