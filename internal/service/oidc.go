package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

type OIDCService struct {
	cfg       configs.OIDCConfig
	secret    string
	configKey string
	ready     bool
	auth      *AuthService
	db        *gorm.DB
	http      *http.Client
	pending   store.SharedChallenges
	mu        sync.Mutex
	cache     *oidcProvider
}

type oidcProvider struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	expires  time.Time
}
type oidcLogin struct {
	Nonce, Verifier    string
	Revision, Sequence int64
}
type OIDCResponse struct {
	Code   string `json:"code"`
	State  string `json:"state"`
	Issuer string `json:"iss,omitempty"`
}

type boundedResponse struct {
	io.Reader
	io.Closer
}
type providerTransport struct{ base http.RoundTripper }

func (t providerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err == nil {
		res.Body = boundedResponse{io.LimitReader(res.Body, 1<<20), res.Body}
	}
	return res, err
}

func NewOIDCService(cfg *configs.Config, db *gorm.DB, a *AuthService) *OIDCService {
	if !cfg.Database.Enabled || cfg.GetStorageType() != "database" {
		db = nil
	}
	provider := cfg.OIDC.Defaults()
	secret := os.Getenv("CILIKUBE_OIDC_CLIENT_SECRET")
	if provider.PublicClient {
		secret = ""
	}
	key := []byte(cfg.Server.EncryptionKey)
	ready := provider.Enabled && provider.Valid(secret) && db != nil && len(key) == 32 && !k8s.IsShowcase() && !configs.IsDesktop()
	return &OIDCService{cfg: provider, configKey: oidcKey([]any{provider, ready}), secret: secret, db: db, ready: ready, auth: a,
		http: &http.Client{Timeout: 7 * time.Second, Transport: providerTransport{http.DefaultTransport},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		pending: store.SharedChallenges{DB: db, Key: key, Domain: "oidc"}}
}

func (s *OIDCService) Public() (bool, string) {
	if s == nil || !s.ready {
		return false, ""
	}
	return true, s.cfg.Name
}
func (s *OIDCService) Origin() string {
	if s == nil || !s.ready {
		return ""
	}
	u, _ := url.Parse(s.cfg.RedirectURL)
	return u.Scheme + "://" + u.Host
}

// Discovery is lazy. The local break-glass account and readiness check never
// depend on a reachable IdP. Cache provider metadata, not access tokens.
func (s *OIDCService) discover(ctx context.Context, force bool) (*oidcProvider, error) {
	if !s.ready {
		return nil, ErrOIDCUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !force && s.cache != nil && time.Now().Before(s.cache.expires) {
		return s.cache, nil
	}
	ctx = oidc.ClientContext(ctx, s.http)
	provider, err := oidc.NewProvider(ctx, s.cfg.Issuer)
	if err != nil {
		return nil, ErrOIDCUnavailable
	}
	var info struct {
		JWKS          string   `json:"jwks_uri"`
		Methods       []string `json:"token_endpoint_auth_methods_supported"`
		Challenges    []string `json:"code_challenge_methods_supported"`
		ResponseTypes []string `json:"response_types_supported"`
	}
	ep := provider.Endpoint()
	if provider.Claims(&info) != nil || !s.cfg.AllowsEndpoint(ep.AuthURL) || !s.cfg.AllowsEndpoint(ep.TokenURL) || !s.cfg.AllowsEndpoint(info.JWKS) ||
		len(info.Challenges) > 0 && !slices.Contains(info.Challenges, "S256") || len(info.ResponseTypes) > 0 && !slices.Contains(info.ResponseTypes, "code") {
		return nil, ErrOIDCUnavailable
	}
	switch {
	case s.cfg.PublicClient:
		ep.AuthStyle = oauth2.AuthStyleInParams
	case len(info.Methods) == 0 || slices.Contains(info.Methods, "client_secret_basic"):
		ep.AuthStyle = oauth2.AuthStyleInHeader
	case slices.Contains(info.Methods, "client_secret_post"):
		ep.AuthStyle = oauth2.AuthStyleInParams
	default:
		return nil, ErrOIDCUnavailable
	}
	s.cache = &oidcProvider{
		oauth:    oauth2.Config{ClientID: s.cfg.ClientID, ClientSecret: s.secret, Endpoint: ep, RedirectURL: s.cfg.RedirectURL, Scopes: s.cfg.Scopes},
		verifier: provider.VerifierContext(ctx, &oidc.Config{ClientID: s.cfg.ClientID}), expires: time.Now().Add(10 * time.Minute),
	}
	return s.cache, nil
}
func (s *OIDCService) Check(ctx context.Context) error {
	_, err := s.discover(ctx, true)
	return err
}
func oidcRandom() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (s *OIDCService) Start(ctx context.Context) (string, string, error) {
	p, err := s.discover(ctx, false)
	if err != nil {
		return "", "", err
	}
	var policy store.OIDCPolicy
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		policy, err = s.policyLock(tx)
		if err != nil || policy.ConfigKey != s.configKey {
			return ErrOIDCUnavailable
		}
		policy.Sequence++
		return tx.Model(&policy).UpdateColumn("sequence", policy.Sequence).Error
	}); err != nil {
		return "", "", ErrOIDCUnavailable
	}
	state, browser := oidcRandom(), oidcRandom()
	pending := oidcLogin{Nonce: oidcRandom(), Verifier: oauth2.GenerateVerifier(), Revision: policy.Revision, Sequence: policy.Sequence}
	if err := s.pending.Put(state+"."+browser, pending, challengeLifetime, challengeLimit); err != nil {
		return "", "", ErrOIDCUnavailable
	}
	return p.oauth.AuthCodeURL(state, oidc.Nonce(pending.Nonce), oauth2.S256ChallengeOption(pending.Verifier)), browser, nil
}

func (s *OIDCService) exchange(ctx context.Context, in OIDCResponse, browser string) (oidcClaims, int64, error) {
	var claims oidcClaims
	var login oidcLogin
	if !s.ready || len(in.Code) == 0 || len(in.Code) > 8192 || len(in.State) != 43 || len(browser) != 43 ||
		(in.Issuer != "" && in.Issuer != s.cfg.Issuer) || !s.pending.Take(in.State+"."+browser, &login, nil) {
		return claims, 0, ErrOIDCRejected
	}
	p, err := s.discover(ctx, false)
	if err != nil {
		return claims, 0, err
	}
	ctx = oidc.ClientContext(ctx, s.http)
	tokens, err := p.oauth.Exchange(ctx, in.Code, oauth2.VerifierOption(login.Verifier))
	if err != nil {
		return claims, 0, ErrOIDCRejected
	}
	raw, ok := tokens.Extra("id_token").(string)
	if !ok || len(raw) > 65536 {
		return claims, 0, ErrOIDCRejected
	}
	id, err := p.verifier.Verify(ctx, raw)
	if err != nil || id.Issuer != s.cfg.Issuer || id.Subject == "" || len(id.Subject) > 255 || id.Nonce != login.Nonce ||
		id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) || !id.Expiry.After(time.Now()) ||
		(id.AccessTokenHash != "" && id.VerifyAccessToken(tokens.AccessToken) != nil) {
		return claims, 0, ErrOIDCRejected
	}
	var fields map[string]json.RawMessage
	if id.Claims(&fields) != nil {
		return claims, 0, ErrOIDCRejected
	}
	var azp string
	if raw, ok := fields["azp"]; ok {
		if json.Unmarshal(raw, &azp) != nil || azp != s.cfg.ClientID {
			return claims, 0, ErrOIDCRejected
		}
	} else if len(id.Audience) > 1 {
		return claims, 0, ErrOIDCRejected
	}
	claims.Sequence = login.Sequence
	claims.Subject = id.Subject
	claims.Expiry = id.Expiry
	_ = json.Unmarshal(fields["name"], &claims.Name)
	// Fail closed on missing, malformed or oversized membership data. A
	// verified subject with no recognized groups must lose old bindings.
	if data, ok := fields[s.cfg.GroupsClaim]; ok {
		if json.Unmarshal(data, &claims.Groups) != nil || len(claims.Groups) > 1024 || slices.ContainsFunc(claims.Groups, func(name string) bool {
			return name == "" || len(name) > 1024 || strings.IndexFunc(name, unicode.IsControl) >= 0
		}) {
			claims.Groups = nil
		}
	}
	return claims, login.Revision, nil
}

func (s *OIDCService) Login(ctx context.Context, in OIDCResponse, browser, ip, ua string) (*models.LoginResponse, error) {
	claims, revision, err := s.exchange(ctx, in, browser)
	if err != nil {
		return nil, err
	}
	user, binding, err := s.syncIdentity(ctx, claims, revision)
	if err != nil {
		if errors.Is(err, ErrOIDCMapping) || errors.Is(err, ErrOIDCRevision) {
			return nil, err
		}
		return nil, ErrOIDCUnavailable
	}
	deadline := time.Now().Add(time.Duration(s.cfg.SessionMinutes) * time.Minute)
	if claims.Expiry.Before(deadline) {
		deadline = claims.Expiry
	}
	result, err := s.auth.finishLoginUntil(&user, ip, ua, "oidc", deadline)
	if err != nil {
		return nil, ErrOIDCUnavailable
	}
	// Close the window between committing a role change and issuing the
	// session if a concurrent login or administrative revocation won.
	var current int64
	if err = s.db.WithContext(ctx).Model(&store.OIDCIdentity{}).Where(&store.OIDCIdentity{UserID: user.ID, Generation: binding.Generation, Authorization: binding.Authorization}).Count(&current).Error; err != nil || current != 1 {
		if parsed, e := auth.ParseToken(result.Token); e == nil {
			_ = s.auth.securityService.InvalidateSession(parsed.SessionID)
		}
		return nil, ErrOIDCRevision
	}
	return result, nil
}
