package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
)

// IsProtectedUsername reports built-in accounts that must never be deleted,
// disabled, or have their roles changed.
func IsProtectedUsername(username string) bool {
	switch strings.ToLower(strings.TrimSpace(username)) {
	case "admin", "guest":
		return true
	default:
		return false
	}
}

// CanHoldAdminRole is true only for the built-in admin username.
// Registered / created users must never receive management (admin) privileges.
func CanHoldAdminRole(username string) bool {
	return strings.EqualFold(strings.TrimSpace(username), "admin")
}

// ValidateRoleChange enforces protected-account and admin-role rules.
func ValidateRoleChange(username, roleName string, assigning bool) error {
	if IsProtectedUsername(username) {
		return fmt.Errorf("cannot change roles for protected account %q", username)
	}
	if assigning && strings.EqualFold(roleName, "admin") && !CanHoldAdminRole(username) {
		return errors.New("admin role can only be held by the built-in admin account")
	}
	return nil
}

// primaryRoleName picks the highest-privilege role for JWT / API compatibility.
// Users may hold multiple roles (e.g. viewer+admin); embedding only the first
// row from the DB would incorrectly deny admin routes.
func primaryRoleName(roles []*store.Role) string {
	priority := map[string]int{"admin": 100, "editor": 50, "viewer": 10}
	best := "viewer"
	bestP := -1
	for _, r := range roles {
		if r == nil {
			continue
		}
		p, ok := priority[r.Name]
		if !ok {
			p = 0
		}
		if p > bestP {
			bestP = p
			best = r.Name
		}
	}
	return best
}

// AuthService provides authentication and user management functionality
type AuthService struct {
	store           store.Store
	config          *configs.Config
	securityService *SecurityService
	auditService    *AuditService
	syncRoles       func(userID uint) error
	mfa             challengeStore[mfaChallenge]
	passkeys        challengeStore[passkeyChallenge]
}

// NewAuthService creates a new AuthService instance
func NewAuthService(store store.Store, config *configs.Config) *AuthService {
	securityService := NewSecurityService(store, config)
	auditService := NewAuditService(store, config)
	return &AuthService{
		store:           store,
		config:          config,
		securityService: securityService,
		auditService:    auditService,
	}
}

// GetSecurityService exposes the security service for middleware wiring
func (s *AuthService) GetSecurityService() *SecurityService {
	return s.securityService
}

// SetRoleSync registers the Casbin grouping refresh used after JIT account creation.
func (s *AuthService) SetRoleSync(fn func(userID uint) error) {
	s.syncRoles = fn
}

// Login authenticates a user with username/password and returns JWT token
func (s *AuthService) Login(req *models.LoginRequest, ipAddress, userAgent string) (*models.LoginResponse, error) {
	// Get user by username
	storeUser, err := s.store.GetUserByUsername(req.Username)
	if err != nil {
		provisioned, ldapErr := s.provisionLDAPUser(req.Username, req.Password)
		if ldapErr != nil || provisioned == nil {
			s.auditService.LogAuthenticationEvent(EventTypeLoginFailed, nil, req.Username, ipAddress, userAgent, false, map[string]interface{}{
				"reason": "user_not_found",
			})
			return nil, errors.New("invalid username or password")
		}
		storeUser = provisioned
		return s.finishLogin(storeUser, ipAddress, userAgent, "ldap")
	}

	if storeUser.AuthSource == "oidc" {
		return nil, errors.New("invalid username or password")
	}
	// Check account lockout status
	isLocked, lockoutEnd, err := s.securityService.CheckAccountLockout(storeUser.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to check account lockout: %w", err)
	}
	if isLocked {
		return nil, fmt.Errorf("account is temporarily locked until %s due to multiple failed login attempts", lockoutEnd.Format("2006-01-02 15:04:05"))
	}

	// Check if user is active
	if !storeUser.IsActive {
		s.auditService.LogAuthenticationEvent(EventTypeLoginFailed, &storeUser.ID, req.Username, ipAddress, userAgent, false, map[string]interface{}{
			"reason": "account_disabled",
		})
		return nil, errors.New("account is disabled")
	}

	// Verify password, then directory bind if local password does not match.
	passwordOK := storeUser.CheckPassword(req.Password)
	method := "password"
	if !passwordOK {
		if s.ldapPasswordOK(storeUser, req.Password) {
			passwordOK = true
			method = "ldap"
		}
	}
	if passwordOK && k8s.IsShowcase() && storeUser.Username == k8s.ShowcaseDirectoryUser {
		method = "ldap"
	}
	if !passwordOK {
		s.auditService.LogAuthenticationEvent(EventTypeLoginFailed, &storeUser.ID, req.Username, ipAddress, userAgent, false, map[string]interface{}{
			"reason": "invalid_password",
		})
		return nil, errors.New("invalid username or password")
	}

	if storeUser.TOTPEnabled {
		challenge, err := s.beginMFA(storeUser)
		if err != nil {
			return nil, err
		}
		user := s.convertStoreUserToModelsUser(storeUser)
		return &models.LoginResponse{
			MFARequired: true,
			MFAToken:    challenge,
			User:        user.ToResponse(),
		}, nil
	}

	if configs.IsDesktop() && req.Password == "12345678" {
		storeUser.MustChangePassword = true
		_ = s.store.UpdateUser(storeUser)
	}

	return s.finishLogin(storeUser, ipAddress, userAgent, method)
}

// RefreshToken generates a new JWT token from a valid existing token
func (s *AuthService) RefreshToken(tokenString string) (*models.TokenResponse, error) {
	// Parse the existing token
	claims, err := auth.ParseToken(tokenString)
	if err != nil {
		return nil, errors.New("invalid token")
	}

	// Check if token is close to expiry (within 1 hour)
	if time.Until(claims.ExpiresAt.Time) > time.Hour {
		return nil, errors.New("token is not eligible for refresh yet")
	}

	// Get user from store to ensure they still exist and are active
	storeUser, err := s.store.GetUserByID(claims.UserID)
	if err != nil {
		return nil, errors.New("user not found")
	}

	if !storeUser.IsActive {
		return nil, errors.New("account is disabled")
	}

	if storeUser.AuthSource == "oidc" {
		return nil, errors.New("sign in through the identity provider again")
	}
	// Convert to models user
	user := s.convertStoreUserToModelsUser(storeUser)

	// Get current roles
	roles, err := s.store.GetUserRoles(storeUser.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user roles: %w", err)
	}

	if len(roles) > 0 {
		user.Role = primaryRoleName(roles)
	} else {
		user.Role = "viewer"
	}

	// Generate new token preserving the existing session
	newToken, expiresAt, err := auth.GenerateToken(&user, claims.SessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to generate new token: %w", err)
	}

	// Create audit log
	s.createAuditLog(&storeUser.ID, "token_refresh", "user", fmt.Sprintf("%d", storeUser.ID), "", "", "Token refreshed successfully")

	return &models.TokenResponse{
		Token:     newToken,
		ExpiresAt: expiresAt,
	}, nil
}

// Logout invalidates a user session
func (s *AuthService) Logout(userID uint, ipAddress, userAgent string) error {
	if err := s.securityService.InvalidateAllUserSessions(userID); err != nil {
		_ = s.auditService.LogAuthenticationEvent(EventTypeLogout, &userID, "", ipAddress, userAgent, false, map[string]any{
			"reason": "session_revocation_unconfirmed",
		})
		return errors.New("could not confirm session revocation")
	}

	details, _ := json.Marshal(map[string]interface{}{
		"ip":         ipAddress,
		"user_agent": userAgent,
		"result":     "success",
	})
	s.createAuditLog(&userID, "logout", "user", fmt.Sprintf("%d", userID), ipAddress, userAgent, string(details))

	return nil
}

// GetUserActivityLog returns paginated audit logs for a user
func (s *AuthService) GetUserActivityLog(userID uint, offset, limit int) ([]*store.AuditLog, int64, error) {
	return s.store.GetAuditLogsByUserID(userID, offset, limit)
}

// Register creates a new user account (public self-registration).
// Always grants viewer only — never management privileges.
func (s *AuthService) Register(req *models.RegisterRequest, ipAddress, userAgent string) (*models.UserResponse, error) {
	if k8s.IsShowcase() {
		return nil, errors.New("registration is disabled in showcase mode")
	}
	if s.config != nil && !s.config.OAuth.AllowRegistration {
		return nil, errors.New("registration is disabled")
	}
	return s.createNonAdminUser(req, req.Username, ipAddress, userAgent, "user_register", []string{"viewer"}, 0)
}

// AdminCreateUser creates a user from the admin console.
// Bypasses public registration toggles but still never grants the admin role.
func (s *AuthService) AdminCreateUser(req *models.RegisterRequest, displayName, ipAddress, userAgent string, names []string, actor uint) (*models.UserResponse, error) {
	if IsProtectedUsername(req.Username) {
		return nil, fmt.Errorf("username %q is reserved for a protected system account", req.Username)
	}
	dn := displayName
	if dn == "" {
		dn = req.Username
	}
	if len(names) == 0 {
		names = []string{"viewer"}
	}
	return s.createNonAdminUser(req, dn, ipAddress, userAgent, "user_create", names, actor)
}

func (s *AuthService) createNonAdminUser(req *models.RegisterRequest, displayName, ipAddress, userAgent, auditAction string, names []string, actor uint) (*models.UserResponse, error) {
	if IsProtectedUsername(req.Username) {
		return nil, fmt.Errorf("username %q is reserved", req.Username)
	}

	// Validate password against security policy
	if validationErrors := s.securityService.ValidatePassword(req.Password); len(validationErrors) > 0 {
		return nil, fmt.Errorf("password validation failed: %s", validationErrors[0].Message)
	}

	// Check if username already exists
	_, err := s.store.GetUserByUsername(req.Username)
	if err == nil {
		return nil, errors.New("username already exists")
	}

	// Check if email already exists
	_, err = s.store.GetUserByEmail(req.Email)
	if err == nil {
		return nil, errors.New("email already exists")
	}

	roles, err := resolveRoleNames(s.store, req.Username, names)
	if err != nil {
		return nil, err
	}
	storeUser := &store.User{
		Username:      req.Username,
		Email:         req.Email,
		DisplayName:   displayName,
		IsActive:      true,
		EmailVerified: false,
	}

	// User input is always plaintext. Hash before taking a database lock.
	if err := storeUser.HashPassword(req.Password); err != nil {
		return nil, errors.New("could not prepare account password")
	}
	if err := s.store.CreateUserWithRoles(storeUser, roleIDs(roles), actor); err != nil {
		return nil, errors.New("could not create account with the selected roles")
	}
	primary := primaryRoleName(roles)

	regDetails, _ := json.Marshal(map[string]interface{}{
		"username":   storeUser.Username,
		"email":      storeUser.Email,
		"ip":         ipAddress,
		"user_agent": userAgent,
		"role":       primary,
		"roles":      names,
		"result":     "success",
	})
	initiator := actor
	if initiator == 0 {
		initiator = storeUser.ID
	}
	s.createAuditLog(&initiator, auditAction, "user", fmt.Sprint(storeUser.ID), ipAddress, userAgent, string(regDetails))
	if actor != 0 && s.syncRoles != nil {
		if err := s.syncRoles(storeUser.ID); err != nil {
			return nil, ErrRoleSync
		}
	}

	user := s.convertStoreUserToModelsUser(storeUser)
	user.Role = primary
	response := user.ToResponse()
	return &response, nil
}

// GetProfile gets detailed user profile information
func (s *AuthService) GetProfile(userID uint) (*models.UserProfileResponse, error) {
	// Get user from store
	storeUser, err := s.store.GetUserByID(userID)
	if err != nil {
		return nil, errors.New("user not found")
	}

	// Convert to models user
	user := s.convertStoreUserToModelsUser(storeUser)

	// Get user roles
	roles, err := s.store.GetUserRoles(userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user roles: %w", err)
	}

	// Set primary role and roles array
	roleNames := make([]string, len(roles))
	for i, role := range roles {
		roleNames[i] = role.Name
	}

	if len(roles) > 0 {
		user.Role = primaryRoleName(roles)
	} else {
		user.Role = "viewer"
		roleNames = []string{"viewer"}
	}

	// Get OAuth providers
	oauthProviders, err := s.store.ListUserOAuthProviders(userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get OAuth providers: %w", err)
	}

	// Convert to profile response
	profile := user.ToProfileResponse()
	profile.TOTPEnabled = storeUser.TOTPEnabled
	profile.AccountReadOnly = k8s.IsShowcase()

	// Set roles array
	profile.Roles = roleNames

	// Add OAuth provider info
	for _, provider := range oauthProviders {
		profile.OAuthProviders = append(profile.OAuthProviders, models.OAuthProviderInfo{
			Provider:       provider.Provider,
			ProviderUserID: provider.ProviderUserID,
			ConnectedAt:    provider.CreatedAt,
			ExpiresAt:      provider.ExpiresAt,
		})
	}

	return &profile, nil
}

// GetProfileLegacy returns profile in legacy format for backward compatibility
func (s *AuthService) GetProfileLegacy(userID uint) (map[string]interface{}, error) {
	profile, err := s.GetProfile(userID)
	if err != nil {
		return nil, err
	}

	// Get user roles for legacy format
	roles, err := s.store.GetUserRoles(userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user roles: %w", err)
	}

	roleNames := make([]string, len(roles))
	for i, role := range roles {
		roleNames[i] = role.Name
	}

	return map[string]interface{}{
		"username": profile.Username,
		"roles":    roleNames,
	}, nil
}

// UpdateProfile updates user profile information
func (s *AuthService) UpdateProfile(userID uint, req *models.UpdateProfileRequest) (*models.UserResponse, error) {
	// Get user from store
	storeUser, err := s.store.GetUserByID(userID)
	if err != nil {
		return nil, errors.New("user not found")
	}

	// Check if email is being changed and if it conflicts
	if req.Email != storeUser.Email {
		_, err := s.store.GetUserByEmail(req.Email)
		if err == nil {
			return nil, errors.New("email is already being used by another user")
		}
	}

	// Update user information
	storeUser.Email = req.Email
	storeUser.DisplayName = req.DisplayName
	storeUser.AvatarURL = req.AvatarURL

	if err := s.store.UpdateUser(storeUser); err != nil {
		return nil, fmt.Errorf("failed to update user: %w", err)
	}

	// Create audit log
	s.createAuditLog(&userID, "profile_update", "user", fmt.Sprintf("%d", userID), "", "", "User profile updated")

	// Convert and return response
	user := s.convertStoreUserToModelsUser(storeUser)
	response := user.ToResponse()
	return &response, nil
}

// ChangePassword changes user password
func (s *AuthService) ChangePassword(userID uint, req *models.ChangePasswordRequest) error {
	// Get user from store
	storeUser, err := s.store.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}

	if storeUser.AuthSource == "oidc" {
		return errors.New("password is managed by the identity provider")
	}
	// Verify old password
	if !storeUser.CheckPassword(req.OldPassword) {
		return errors.New("old password is incorrect")
	}

	if req.OldPassword == req.NewPassword {
		return errors.New("new password must be different from the current password")
	}

	// Validate new password against security policy
	if validationErrors := s.securityService.ValidatePassword(req.NewPassword); len(validationErrors) > 0 {
		return fmt.Errorf("password validation failed: %s", validationErrors[0].Message)
	}

	// Update password
	if err := storeUser.HashPassword(req.NewPassword); err != nil {
		return fmt.Errorf("failed to hash new password: %w", err)
	}
	revoked, err := s.store.ChangePasswordAndRevokeSessions(storeUser)
	if err != nil {
		return errors.New("password change was not confirmed, check the account and try again")
	}
	_ = s.auditService.LogAuthenticationEvent(EventTypePasswordChange, &userID, storeUser.Username, "", "", true, map[string]any{
		"revoked_sessions": revoked,
	})

	return nil
}

// UserDirectory lists non-sensitive account details with all role names.
func (s *AuthService) UserDirectory(query store.UserQuery) ([]store.UserEntry, int64, error) {
	return s.store.UserDirectory(query)
}

// GetUserList gets paginated user list (admin function)
func (s *AuthService) GetUserList(page, pageSize int) ([]models.UserResponse, int64, error) {
	offset := (page - 1) * pageSize
	storeUsers, total, err := s.store.ListUsers(offset, pageSize)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get user list: %w", err)
	}

	// Convert to response format
	responses := make([]models.UserResponse, len(storeUsers))
	for i, storeUser := range storeUsers {
		user := s.convertStoreUserToModelsUser(storeUser)

		// Get user roles for primary role
		roles, err := s.store.GetUserRoles(storeUser.ID)
		if err == nil && len(roles) > 0 {
			user.Role = primaryRoleName(roles)
		} else {
			user.Role = "viewer"
		}

		responses[i] = user.ToResponse()
	}

	return responses, total, nil
}

// UpdateUserStatus updates user active status (admin function)
func (s *AuthService) UpdateUserStatus(userID uint, isActive bool) error {
	storeUser, err := s.store.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}

	if !isActive && IsProtectedUsername(storeUser.Username) {
		return fmt.Errorf("cannot disable protected account %q", storeUser.Username)
	}

	if err := s.store.SetUserActive(storeUser, isActive); err != nil {
		return fmt.Errorf("failed to update user status: %w", err)
	}

	// Create audit log
	status := "activated"
	if !isActive {
		status = "deactivated"
	}
	s.createAuditLog(nil, "user_status_change", "user", fmt.Sprintf("%d", userID), "", "", fmt.Sprintf("User %s", status))

	return nil
}

// ResetUserMFA clears an authenticator so a locked-out user can sign in with a password again.
func (s *AuthService) ResetUserMFA(userID uint) error {
	storeUser, err := s.store.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}
	if storeUser.AuthSource == "oidc" {
		return errors.New("authenticators are managed by the identity provider")
	}
	storeUser.TOTPEnabled = false
	storeUser.TOTPSecret = ""
	if err := s.store.UpdateTOTP(storeUser); err != nil {
		return err
	}
	if err := s.securityService.InvalidateAllUserSessions(userID); err != nil {
		return fmt.Errorf("authenticator reset, could not revoke sessions: %w", err)
	}
	s.createAuditLog(nil, "mfa_reset", "user", fmt.Sprintf("%d", userID), "", "", "admin cleared totp")
	return nil
}

// DeleteUser deletes a user (admin function)
func (s *AuthService) DeleteUser(userID uint) error {
	storeUser, err := s.store.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}
	if storeUser.AuthSource == "oidc" {
		return errors.New("disable the federated account to retain its identity binding")
	}
	if IsProtectedUsername(storeUser.Username) {
		return fmt.Errorf("cannot delete protected account %q", storeUser.Username)
	}

	if err := s.securityService.InvalidateAllUserSessions(userID); err != nil {
		return fmt.Errorf("could not revoke sessions before deleting account: %w", err)
	}
	if err := s.store.DeleteUser(userID); err != nil {
		return fmt.Errorf("failed to delete user: %w", err)
	}

	// Create audit log
	details, _ := json.Marshal(map[string]interface{}{
		"username": storeUser.Username,
		"result":   "deleted",
	})
	s.createAuditLog(nil, "user_delete", "user", fmt.Sprintf("%d", userID), "", "", string(details))

	return nil
}

// Helper methods

// convertStoreUserToModelsUser converts store.User to models.User
func (s *AuthService) convertStoreUserToModelsUser(storeUser *store.User) models.User {
	return models.User{
		AuthSource:         storeUser.AuthSource,
		ID:                 storeUser.ID,
		Username:           storeUser.Username,
		Email:              storeUser.Email,
		DisplayName:        storeUser.DisplayName,
		AvatarURL:          storeUser.AvatarURL,
		Role:               "viewer", // Will be set by caller based on roles
		IsActive:           storeUser.IsActive,
		EmailVerified:      storeUser.EmailVerified,
		MustChangePassword: storeUser.MustChangePassword,
		LastLogin:          storeUser.LastLoginAt,
		CreatedAt:          storeUser.CreatedAt,
		UpdatedAt:          storeUser.UpdatedAt,
	}
}

// GetUserSessions returns active sessions for a user
func (s *AuthService) GetUserSessions(userID uint) ([]*SessionInfo, error) {
	return s.securityService.GetUserSessions(userID), nil
}

// InvalidateUserSession invalidates a specific user session
func (s *AuthService) InvalidateUserSession(userID uint, sessionID string) error {
	// Verify the session belongs to the user
	sessions := s.securityService.GetUserSessions(userID)
	found := false
	for _, session := range sessions {
		if session.SessionID == sessionID {
			found = true
			break
		}
	}

	if !found {
		return errors.New("session not found or does not belong to user")
	}

	return s.securityService.InvalidateSession(sessionID)
}

// GetUserSecurityInfo returns security events and warnings for a user
func (s *AuthService) GetUserSecurityInfo(userID uint) ([]*store.AuditLog, []string, error) {
	// Get recent audit logs for the user
	events, _, err := s.store.GetAuditLogsByUserID(userID, 0, 50)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get audit logs: %w", err)
	}

	// Get suspicious activity warnings
	warnings, err := s.securityService.DetectSuspiciousActivity(userID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to detect suspicious activity: %w", err)
	}

	return events, warnings, nil
}

// ValidatePassword validates a password against security policy
func (s *AuthService) ValidatePassword(password string) (*models.ValidatePasswordResponse, error) {
	validationErrors := s.securityService.ValidatePassword(password)

	// Convert security service errors to model errors
	modelErrors := make([]models.PasswordValidationError, len(validationErrors))
	for i, err := range validationErrors {
		modelErrors[i] = models.PasswordValidationError{
			Field:   err.Field,
			Message: err.Message,
		}
	}

	response := &models.ValidatePasswordResponse{
		Valid:  len(validationErrors) == 0,
		Errors: modelErrors,
	}

	return response, nil
}

// createAuditLog creates an audit log entry
func (s *AuthService) createAuditLog(userID *uint, action, resource, resourceID, ipAddress, userAgent, details string) {
	auditLog := &store.AuditLog{
		UserID:     userID,
		Action:     action,
		Resource:   resource,
		ResourceID: resourceID,
		IPAddress:  ipAddress,
		UserAgent:  userAgent,
		Details:    auditDetailsJSON(details),
	}

	// Don't fail the main operation if audit logging fails
	if err := s.store.CreateAuditLog(auditLog); err != nil {
		fmt.Printf("Failed to create audit log: %v\n", err)
	}
}
