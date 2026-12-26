package service

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
)

var ErrRoleSync = errors.New("account saved but permission synchronization failed")

// RoleService provides role management functionality
type RoleService struct {
	store             store.Store
	permissionService *PermissionService
}

// NewRoleService creates a new RoleService instance
func NewRoleService(store store.Store) *RoleService {
	return &RoleService{
		store: store,
	}
}

// SetPermissionService sets the permission service for role synchronization
func (s *RoleService) SetPermissionService(permissionService *PermissionService) {
	s.permissionService = permissionService
}

// CreateRole creates a new role
func (s *RoleService) CreateRole(req *models.CreateRoleRequest) (*models.RoleResponse, error) {
	if err := validateLogicalPermissions(req.Permissions); err != nil {
		return nil, err
	}
	// Check if role name already exists
	_, err := s.store.GetRoleByName(req.Name)
	if err == nil {
		return nil, errors.New("role with this name already exists")
	}

	// Create new role
	role := &store.Role{
		Name:        req.Name,
		DisplayName: req.DisplayName,
		Description: req.Description,
		IsSystem:    false, // User-created roles are not system roles
	}

	if err := s.store.CreateRole(role); err != nil {
		return nil, fmt.Errorf("failed to create role: %w", err)
	}

	if len(req.Permissions) > 0 && s.permissionService != nil {
		if err := s.permissionService.SetLogicalPermissionsForRole(role.Name, req.Permissions); err != nil {
			return nil, fmt.Errorf("failed to set role permissions: %w", err)
		}
	}

	// Create audit log
	s.createAuditLog(nil, "role_create", "role", fmt.Sprintf("%d", role.ID), "", "", fmt.Sprintf("Role '%s' created", role.Name))

	// Convert to response
	response := s.convertStoreRoleToResponse(role)
	return &response, nil
}

// UpdateRole updates an existing role
func (s *RoleService) UpdateRole(roleID uint, req *models.UpdateRoleRequest) (*models.RoleResponse, error) {
	if err := validateLogicalPermissions(req.Permissions); err != nil {
		return nil, err
	}
	// Get existing role
	role, err := s.store.GetRoleByID(roleID)
	if err != nil {
		return nil, errors.New("role not found")
	}

	// Check if it's a system role (system roles cannot be modified)
	if role.IsSystem {
		return nil, errors.New("system roles cannot be modified")
	}

	// Update role fields
	role.DisplayName = req.DisplayName
	role.Description = req.Description

	if err := s.store.UpdateRole(role); err != nil {
		return nil, fmt.Errorf("failed to update role: %w", err)
	}

	if req.Permissions != nil && s.permissionService != nil {
		if err := s.permissionService.SetLogicalPermissionsForRole(role.Name, req.Permissions); err != nil {
			return nil, fmt.Errorf("failed to update role permissions: %w", err)
		}
	}

	// Create audit log
	s.createAuditLog(nil, "role_update", "role", fmt.Sprintf("%d", role.ID), "", "", fmt.Sprintf("Role '%s' updated", role.Name))

	// Convert to response
	response := s.convertStoreRoleToResponse(role)
	return &response, nil
}

// DeleteRole deletes a role
func (s *RoleService) DeleteRole(roleID uint) error {
	// Get existing role
	role, err := s.store.GetRoleByID(roleID)
	if err != nil {
		return errors.New("role not found")
	}

	// Check if it's a system role (system roles cannot be deleted)
	if role.IsSystem {
		return errors.New("system roles cannot be deleted")
	}

	// Check if role is assigned to any users
	users, err := s.store.GetRoleUsers(roleID)
	if err != nil {
		return fmt.Errorf("failed to check role assignments: %w", err)
	}

	if len(users) > 0 {
		return fmt.Errorf("cannot delete role: it is assigned to %d user(s)", len(users))
	}

	// Delete role
	if err := s.store.DeleteRole(roleID); err != nil {
		return fmt.Errorf("failed to delete role: %w", err)
	}

	if s.permissionService != nil {
		if err := s.permissionService.ClearRolePolicies(role.Name); err != nil {
			fmt.Printf("Failed to clear Casbin policies for deleted role %s: %v\n", role.Name, err)
		}
	}

	// Create audit log
	s.createAuditLog(nil, "role_delete", "role", fmt.Sprintf("%d", roleID), "", "", fmt.Sprintf("Role '%s' deleted", role.Name))

	return nil
}

// GetRolePermissions returns logical permissions assigned to a role
func (s *RoleService) GetRolePermissions(roleID uint) ([]string, error) {
	role, err := s.store.GetRoleByID(roleID)
	if err != nil {
		return nil, errors.New("role not found")
	}

	if s.permissionService == nil {
		return []string{}, nil
	}

	return s.permissionService.GetLogicalPermissionsForRole(role.Name)
}

// SetRolePermissions replaces logical permissions for a role
func (s *RoleService) SetRolePermissions(roleID uint, permissions []string) error {
	role, err := s.store.GetRoleByID(roleID)
	if err != nil {
		return errors.New("role not found")
	}

	if role.IsSystem {
		return errors.New("system role permissions cannot be modified")
	}

	if s.permissionService == nil {
		return errors.New("permission service not available")
	}

	if err := s.permissionService.SetLogicalPermissionsForRole(role.Name, permissions); err != nil {
		return err
	}

	s.createAuditLog(nil, "role_permissions_update", "role", fmt.Sprintf("%d", roleID), "", "",
		fmt.Sprintf("Permissions updated for role '%s'", role.Name))
	return nil
}

// GetRole gets a role by ID
func (s *RoleService) GetRole(roleID uint) (*models.RoleResponse, error) {
	role, err := s.store.GetRoleByID(roleID)
	if err != nil {
		return nil, errors.New("role not found")
	}

	// Get user count for this role
	users, err := s.store.GetRoleUsers(roleID)
	if err != nil {
		return nil, fmt.Errorf("failed to get role users: %w", err)
	}

	response := s.convertStoreRoleToResponse(role)
	response.UserCount = len(users)
	return &response, nil
}

// GetRoleByName gets a role by name
func (s *RoleService) GetRoleByName(name string) (*models.RoleResponse, error) {
	role, err := s.store.GetRoleByName(name)
	if err != nil {
		return nil, errors.New("role not found")
	}

	// Get user count for this role
	users, err := s.store.GetRoleUsers(role.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get role users: %w", err)
	}

	response := s.convertStoreRoleToResponse(role)
	response.UserCount = len(users)
	return &response, nil
}

// ListRoles gets all roles
func (s *RoleService) ListRoles() ([]models.RoleResponse, error) {
	roles, err := s.store.ListRoles()
	if err != nil {
		return nil, fmt.Errorf("failed to list roles: %w", err)
	}

	responses := make([]models.RoleResponse, len(roles))
	for i, role := range roles {
		// Get user count for each role
		users, err := s.store.GetRoleUsers(role.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get role users: %w", err)
		}

		responses[i] = s.convertStoreRoleToResponse(role)
		responses[i].UserCount = len(users)
	}

	return responses, nil
}

// SyncPermissions refreshes Casbin groupings for a user from DB roles.
func (s *RoleService) SyncPermissions(userID uint) error {
	if s.permissionService == nil {
		return nil
	}
	return s.permissionService.SyncUserRoles(userID)
}

// Apply single-role operations to the same snapshot as a full replacement.
// The store will reject a racing edit instead of overwriting the other admin.
func (s *RoleService) AssignRoleToUser(userID, roleID, actor uint) error {
	return s.changeRoles(userID, actor, nil, func(current []uint) ([]uint, error) {
		return append(current, roleID), nil
	})
}

func (s *RoleService) RemoveRoleFromUser(userID, roleID, actor uint) error {
	return s.changeRoles(userID, actor, nil, func(current []uint) ([]uint, error) {
		if !slices.Contains(current, roleID) {
			return nil, errors.New("user does not have this role")
		}
		return slices.DeleteFunc(current, func(id uint) bool { return id == roleID }), nil
	})
}

func (s *RoleService) AssignRolesToUser(userID uint, roleIDs []uint, actor uint) error {
	return s.changeRoles(userID, actor, nil, func([]uint) ([]uint, error) { return roleIDs, nil })
}

// resolveRoleNames validates the entire selection before creating an account
// or changing its profile. Avoid loading every member of each selected role.
func resolveRoleNames(db store.RoleStore, username string, names []string) ([]*store.Role, error) {
	roles, err := db.ListRoles()
	if err != nil {
		return nil, errors.New("could not read available roles")
	}
	byName := make(map[string]*store.Role, len(roles))
	for _, role := range roles {
		byName[role.Name] = role
	}
	selected := make([]*store.Role, 0, len(names))
	for _, name := range names {
		if err := ValidateRoleChange(username, name, true); err != nil {
			return nil, err
		}
		role, found := byName[name]
		if !found {
			return nil, errors.New("unknown role")
		}
		if role == nil {
			return nil, errors.New("duplicate role")
		}
		byName[name] = nil
		selected = append(selected, role)
	}
	return selected, nil
}

func roleIDs(roles []*store.Role) []uint {
	ids := make([]uint, len(roles))
	for i, role := range roles {
		ids[i] = role.ID
	}
	return ids
}

func (s *RoleService) UpdateUserWithRoles(userID, actor uint, req *models.UpdateUserRequest) error {
	if req == nil || len(req.Roles) == 0 {
		return errors.New("role selection required")
	}
	return s.changeRoles(userID, actor, req, nil)
}

func (s *RoleService) changeRoles(userID, actor uint, req *models.UpdateUserRequest, edit func([]uint) ([]uint, error)) error {
	user, err := s.store.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}
	if user.AuthSource == "oidc" {
		return errors.New("roles are managed by OIDC group mappings")
	}
	if IsProtectedUsername(user.Username) {
		return fmt.Errorf("cannot change roles for protected account %q", user.Username)
	}
	current, err := s.store.GetUserRoles(userID)
	if err != nil {
		return fmt.Errorf("failed to get current user roles: %w", err)
	}
	before := roleIDs(current)
	change := store.RoleChange{UserID: userID, Actor: actor, Before: before}
	var next []uint
	statusChanged := false
	if req == nil {
		next, err = edit(slices.Clone(before))
	} else {
		if req.ExpectedUpdatedAt != nil && !req.ExpectedUpdatedAt.Equal(user.UpdatedAt) {
			return store.ErrRoleConflict
		}
		if req.ExpectedRoles != nil {
			known := make([]string, len(current))
			for i, role := range current {
				known[i] = role.Name
			}
			slices.Sort(known)
			expected := slices.Clone(req.ExpectedRoles)
			slices.Sort(expected)
			if !slices.Equal(expected, known) {
				return store.ErrRoleConflict
			}
		}
		selected, resolveErr := resolveRoleNames(s.store, user.Username, req.Roles)
		if resolveErr != nil {
			return resolveErr
		}
		next = roleIDs(selected)
		user.Email, user.DisplayName = req.Email, req.DisplayName
		if req.AvatarURL != nil {
			user.AvatarURL = *req.AvatarURL
		}
		if req.IsActive != nil {
			statusChanged = user.IsActive != *req.IsActive
			user.IsActive = *req.IsActive
		}
		change.Profile = user
	}
	if err != nil {
		return err
	}
	added := make(map[uint]*store.Role)
	for _, id := range next {
		if slices.Contains(before, id) || added[id] != nil {
			continue
		}
		role, err := s.store.GetRoleByID(id)
		if err != nil || id == 0 {
			return fmt.Errorf("role with ID %d not found", id)
		}
		if err := ValidateRoleChange(user.Username, role.Name, true); err != nil {
			return err
		}
		added[id] = role
	}
	change.After = next
	if err := s.store.ChangeUserRoles(change); err != nil {
		return err
	}
	if req != nil {
		s.createAuditLog(&actor, "profile_update", "user", fmt.Sprint(userID), "", "", "User profile updated")
		if statusChanged {
			s.createAuditLog(&actor, "user_status_change", "user", fmt.Sprint(userID), "", "", fmt.Sprintf("Active: %t", user.IsActive))
		}
	}
	for _, role := range current {
		if !slices.Contains(next, role.ID) {
			s.createAuditLog(&actor, "role_remove", "user_role", fmt.Sprintf("%d_%d", userID, role.ID), "", "",
				fmt.Sprintf("Role '%s' removed from user %d", role.Name, userID))
		}
	}
	for _, role := range added {
		s.createAuditLog(&actor, "role_assign", "user_role", fmt.Sprintf("%d_%d", userID, role.ID), "", "",
			fmt.Sprintf("Role '%s' assigned to user %d", role.Name, userID))
	}
	if err := s.SyncPermissions(userID); err != nil {
		return fmt.Errorf("%w: %w", ErrRoleSync, err)
	}
	return nil
}

// GetUserRoles gets all roles assigned to a user
func (s *RoleService) GetUserRoles(userID uint) ([]models.RoleResponse, error) {
	// Check if user exists
	_, err := s.store.GetUserByID(userID)
	if err != nil {
		return nil, errors.New("user not found")
	}

	roles, err := s.store.GetUserRoles(userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user roles: %w", err)
	}

	responses := make([]models.RoleResponse, len(roles))
	for i, role := range roles {
		responses[i] = s.convertStoreRoleToResponse(role)
	}

	return responses, nil
}

// GetRoleUsers gets all users assigned to a role
func (s *RoleService) GetRoleUsers(roleID uint) ([]models.UserRoleResponse, error) {
	// Check if role exists
	_, err := s.store.GetRoleByID(roleID)
	if err != nil {
		return nil, errors.New("role not found")
	}

	users, err := s.store.GetRoleUsers(roleID)
	if err != nil {
		return nil, fmt.Errorf("failed to get role users: %w", err)
	}

	responses := make([]models.UserRoleResponse, len(users))
	for i, user := range users {
		// Get all roles for this user
		userRoles, err := s.store.GetUserRoles(user.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get user roles: %w", err)
		}

		roleResponses := make([]models.RoleResponse, len(userRoles))
		for j, userRole := range userRoles {
			roleResponses[j] = s.convertStoreRoleToResponse(userRole)
		}

		responses[i] = models.UserRoleResponse{
			UserID:     user.ID,
			Username:   user.Username,
			Roles:      roleResponses,
			AssignedAt: time.Now(), // TODO: Get actual assignment time from UserRole table
		}
	}

	return responses, nil
}

// InitializeDefaultRoles creates the default system roles if they don't exist
func (s *RoleService) InitializeDefaultRoles() error {
	defaultRoles := []store.Role{
		{
			Name:        "admin",
			DisplayName: "Administrator",
			Description: "System administrator with all permissions",
			IsSystem:    true,
		},
		{
			Name:        "editor",
			DisplayName: "Editor",
			Description: "Can edit most resources, but cannot manage users and clusters",
			IsSystem:    true,
		},
		{
			Name:        "viewer",
			DisplayName: "Viewer",
			Description: "Can only view resources, cannot perform modification operations",
			IsSystem:    true,
		},
	}

	for _, defaultRole := range defaultRoles {
		// Check if role already exists
		_, err := s.store.GetRoleByName(defaultRole.Name)
		if err == nil {
			// Role already exists, skip
			continue
		}

		// Create the role
		role := defaultRole // Create a copy
		if err := s.store.CreateRole(&role); err != nil {
			return fmt.Errorf("failed to create default role '%s': %w", defaultRole.Name, err)
		}

		// Create audit log
		s.createAuditLog(nil, "role_create", "role", fmt.Sprintf("%d", role.ID), "", "",
			fmt.Sprintf("Default system role '%s' initialized", role.Name))
	}

	return nil
}

// Helper methods

// convertStoreRoleToResponse converts store.Role to models.RoleResponse
func (s *RoleService) convertStoreRoleToResponse(role *store.Role) models.RoleResponse {
	// Determine role type
	roleType := "custom"
	if role.IsSystem {
		roleType = "system"
	}

	mainPermissions := []string{}
	if s.permissionService != nil {
		if perms, err := s.permissionService.GetLogicalPermissionsForRole(role.Name); err == nil {
			mainPermissions = perms
		}
	}

	return models.RoleResponse{
		ID:              role.ID,
		Name:            role.Name,
		DisplayName:     role.DisplayName,
		Description:     role.Description,
		Type:            roleType,
		IsSystem:        role.IsSystem,
		CreatedAt:       role.CreatedAt,
		UpdatedAt:       role.UpdatedAt,
		MainPermissions: mainPermissions,
		PermissionCount: len(mainPermissions),
	}
}

// createAuditLog creates an audit log entry
func (s *RoleService) createAuditLog(userID *uint, action, resource, resourceID, ipAddress, userAgent, details string) {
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
