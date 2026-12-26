package service

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	idauth "github.com/ciliverse/cilikube/internal/auth"
	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
	appauth "github.com/ciliverse/cilikube/pkg/auth"
)

// Login challenges are single
// use. An enrollment secret is held only until proof or expiry and is bound
// to the session that requested it.
type mfaChallenge struct {
	UserID  uint
	Updated time.Time
	Secret  string
}

func (s *AuthService) beginMFA(user *store.User) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	if err := s.mfa.put("login:"+token, mfaChallenge{UserID: user.ID, Updated: user.UpdatedAt}); err != nil {
		return "", err
	}
	return token, nil
}

// VerifyMFA completes a password login that is waiting on a TOTP code.
func (s *AuthService) VerifyMFA(mfaToken, code, ipAddress, userAgent string) (*models.LoginResponse, error) {
	challenge, ok := s.mfa.consume("login:"+mfaToken, nil)
	if !ok {
		return nil, errors.New("mfa challenge expired")
	}
	user, err := s.store.GetUserByID(challenge.UserID)
	if err != nil || !user.IsActive || !user.TOTPEnabled || user.TOTPSecret == "" || !user.UpdatedAt.Equal(challenge.Updated) {
		return nil, errors.New("mfa challenge expired")
	}
	if !idauth.ValidateTOTP(user.TOTPSecret, code, time.Now()) {
		_ = s.auditService.LogAuthenticationEvent(EventTypeLoginFailed, &user.ID, user.Username, ipAddress, userAgent, false, map[string]any{"reason": "invalid_authenticator_code"})
		return nil, errors.New("invalid authenticator code")
	}
	return s.finishLogin(user, ipAddress, userAgent, "totp")
}

// BeginTOTPSetup never replaces an active factor. HA enrollment state is encrypted.
func (s *AuthService) BeginTOTPSetup(userID uint, sessionID string) (secret, url string, err error) {
	user, err := s.store.GetUserByID(userID)
	if err != nil || !user.IsActive || user.AuthSource == "oidc" || sessionID == "" {
		return "", "", errors.New("active session required")
	}
	if user.TOTPEnabled {
		return "", "", errors.New("authenticator already enabled")
	}
	secret, err = idauth.GenerateTOTPSecret()
	if err != nil {
		return "", "", err
	}
	if err := s.mfa.put("setup:"+sessionID, mfaChallenge{UserID: user.ID, Updated: user.UpdatedAt, Secret: secret}); err != nil {
		return "", "", err
	}
	return secret, idauth.TOTPAuthURL("CiliKube", user.Username, secret), nil
}

// ConfirmTOTP turns on MFA after the user proves they can generate a code.
func (s *AuthService) ConfirmTOTP(userID uint, sessionID, code string) error {
	user, err := s.store.GetUserByID(userID)
	if err != nil || !user.IsActive || user.TOTPEnabled || sessionID == "" {
		return errors.New("authenticator setup unavailable")
	}
	invalidCode := false
	challenge, ok := s.mfa.consume("setup:"+sessionID, func(c mfaChallenge) bool {
		if c.UserID != userID || !user.UpdatedAt.Equal(c.Updated) {
			return false
		}
		invalidCode = !idauth.ValidateTOTP(c.Secret, code, time.Now())
		return invalidCode
	})
	if invalidCode {
		return errors.New("invalid authenticator code")
	}
	if !ok || challenge.UserID != userID || !user.UpdatedAt.Equal(challenge.Updated) {
		return errors.New("authenticator setup expired")
	}
	user.TOTPEnabled = true
	user.TOTPSecret = challenge.Secret
	return s.store.UpdateTOTP(user)
}

// DisableTOTP turns MFA off when the current code matches.
func (s *AuthService) DisableTOTP(userID uint, code string) error {
	user, err := s.store.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}
	if !user.IsActive || !user.TOTPEnabled || user.TOTPSecret == "" || !idauth.ValidateTOTP(user.TOTPSecret, code, time.Now()) {
		return errors.New("invalid authenticator code")
	}
	user.TOTPEnabled = false
	user.TOTPSecret = ""
	return s.store.UpdateTOTP(user)
}

func (s *AuthService) finishLogin(storeUser *store.User, ipAddress, userAgent, method string) (*models.LoginResponse, error) {
	return s.finishLoginUntil(storeUser, ipAddress, userAgent, method, time.Time{})
}

func (s *AuthService) finishLoginUntil(storeUser *store.User, ipAddress, userAgent, method string, deadline time.Time) (*models.LoginResponse, error) {
	if storeUser.AuthSource == "oidc" && (method != "oidc" || !deadline.After(time.Now())) {
		return nil, errors.New("sign in through the configured identity provider")
	}
	now := time.Now()
	storeUser.LastLoginAt = &now
	if err := s.store.UpdateLoginTime(storeUser.ID, now); err != nil {
		return nil, errors.New("account unavailable")
	}
	if s.syncRoles != nil {
		if err := s.syncRoles(storeUser.ID); err != nil {
			return nil, errors.New("failed to load user permissions")
		}
	}
	sessionID, err := s.securityService.createSessionUntil(storeUser.ID, ipAddress, userAgent, deadline)
	if err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}
	// A simultaneous password change, factor reset, deletion or disable can
	// complete between credential validation and the new session insert.
	current, err := s.store.GetUserByID(storeUser.ID)
	if err != nil || !current.IsActive || current.PasswordHash != storeUser.PasswordHash ||
		current.MustChangePassword != storeUser.MustChangePassword ||
		current.TOTPEnabled != storeUser.TOTPEnabled || current.TOTPSecret != storeUser.TOTPSecret {
		_ = s.securityService.InvalidateSession(sessionID)
		return nil, errors.New("account changed, sign in again")
	}
	// Read the role only after insertion. A concurrent change either revokes
	// this session or commits first, in which case the JWT gets the new role.
	user := s.convertStoreUserToModelsUser(current)
	roles, err := s.store.GetUserRoles(current.ID)
	if err != nil {
		_ = s.securityService.InvalidateSession(sessionID)
		return nil, fmt.Errorf("failed to get user roles: %w", err)
	}
	user.Role = primaryRoleName(roles)
	token, expiresAt, err := appauth.GenerateTokenUntil(&user, sessionID, deadline)
	if err != nil {
		_ = s.securityService.InvalidateSession(sessionID)
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}
	// Count one login only after both session and token creation succeed.
	loginDetails, _ := json.Marshal(map[string]interface{}{
		"username": storeUser.Username, "ip": ipAddress, "user_agent": userAgent,
		"method": method, "result": "success",
	})
	s.createAuditLog(&storeUser.ID, "login", "user", fmt.Sprintf("%d", storeUser.ID), ipAddress, userAgent, string(loginDetails))
	return &models.LoginResponse{Token: token, ExpiresAt: expiresAt, User: user.ToResponse()}, nil
}
