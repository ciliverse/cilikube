package handlers

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
)

func parseRoleCSV(roles string) []string {
	if strings.TrimSpace(roles) == "" {
		return nil
	}
	parts := strings.Split(roles, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// UserManagementHandler handles user management operations for administrators
type UserManagementHandler struct {
	authService *service.AuthService
	roleService *service.RoleService
}

// NewUserManagementHandler creates a new UserManagementHandler instance
func NewUserManagementHandler(authService *service.AuthService, roleService *service.RoleService) *UserManagementHandler {
	return &UserManagementHandler{
		authService: authService,
		roleService: roleService,
	}
}

// ListUsers gets paginated list of users with optional search
func (h *UserManagementHandler) ListUsers(c *gin.Context) {
	// Parse pagination parameters
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	search := strings.TrimSpace(c.Query("search"))
	status := c.Query("status") // active, inactive, all

	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	if page > math.MaxInt/pageSize || len(search) > 512 {
		utils.ApiError(c, http.StatusBadRequest, "Invalid user directory query")
		return
	}
	query := store.UserQuery{Offset: (page - 1) * pageSize, Limit: pageSize, Search: search}
	switch status {
	case "", "all":
	case "active", "inactive":
		active := status == "active"
		query.Active = &active
	default:
		utils.ApiError(c, http.StatusBadRequest, "Invalid account status")
		return
	}
	users, total, err := h.authService.UserDirectory(query)
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to get user list")
		return
	}

	response := gin.H{
		"data": users,
		"pagination": gin.H{
			"page":        page,
			"page_size":   pageSize,
			"total":       total,
			"total_pages": (total + int64(pageSize) - 1) / int64(pageSize),
		},
		"filters": gin.H{
			"search": search,
			"status": status,
		},
	}

	utils.ApiSuccess(c, response, "User list retrieved successfully")
}

// GetUser gets a specific user by ID
func (h *UserManagementHandler) GetUser(c *gin.Context) {
	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid user ID")
		return
	}

	// Get user profile
	profile, err := h.authService.GetProfile(uint(userID))
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, "User not found", err.Error())
		return
	}

	// Get user roles
	roles, err := h.roleService.GetUserRoles(uint(userID))
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to get user roles", err.Error())
		return
	}

	// Create enhanced response
	response := gin.H{
		"id":              profile.ID,
		"username":        profile.Username,
		"email":           profile.Email,
		"display_name":    profile.DisplayName,
		"avatar_url":      profile.AvatarURL,
		"is_active":       profile.IsActive,
		"email_verified":  profile.EmailVerified,
		"last_login":      profile.LastLogin,
		"created_at":      profile.CreatedAt,
		"updated_at":      profile.UpdatedAt,
		"roles":           roles,
		"oauth_providers": profile.OAuthProviders,
	}

	utils.ApiSuccess(c, response, "User retrieved successfully")
}

// CreateUser creates a new user (admin function)
func (h *UserManagementHandler) CreateUser(c *gin.Context) {
	var req models.CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}

	// Validate password confirmation
	if req.Password != req.ConfirmPassword {
		utils.ApiError(c, http.StatusBadRequest, "Password and confirm password do not match")
		return
	}

	safeRoles := parseRoleCSV(req.Roles)
	if len(safeRoles) == 0 {
		safeRoles = []string{"viewer"}
	}

	registerReq := models.RegisterRequest{
		Username: req.Username,
		Email:    req.Email,
		Password: req.Password,
	}

	actor, _, _, _ := auth.GetCurrentUser(c)
	createdUser, err := h.authService.AdminCreateUser(&registerReq, req.DisplayName, auth.AuditClientIP(c), c.GetHeader("User-Agent"), safeRoles, actor)
	if errors.Is(err, service.ErrRoleSync) {
		writeRoleChangeError(c, err)
		return
	}
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Failed to create user", err.Error())
		return
	}

	response := models.CreateUserResponse{
		Username: createdUser.Username,
		Email:    createdUser.Email,
		Roles:    strings.Join(safeRoles, ","),
		Status:   "created",
	}

	utils.ApiSuccess(c, response, "User created successfully")
}

// A failed post-commit policy refresh needs a different response from a
// rejected edit. Never expose database errors or encourage a blind retry.
func writeRoleChangeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrRoleConflict):
		utils.ApiError(c, http.StatusConflict, "Account changed, refresh before editing")
	case errors.Is(err, service.ErrRoleSync):
		utils.ApiError(c, http.StatusServiceUnavailable, "Account saved, verify permission synchronization")
	default:
		utils.ApiError(c, http.StatusBadRequest, "Failed to update user, verify the email and roles")
	}
}

// UpdateUser updates user information (admin function)
func (h *UserManagementHandler) UpdateUser(c *gin.Context) {
	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid user ID")
		return
	}

	var req models.UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}

	uid := uint(userID)

	// Check if user exists
	profile, err := h.authService.GetProfile(uid)
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, "User not found", err.Error())
		return
	}

	if profile.AuthSource == "oidc" && len(req.Roles) > 0 {
		utils.ApiError(c, http.StatusBadRequest, "OIDC roles are managed by group mappings")
		return
	}
	if service.IsProtectedUsername(profile.Username) && (req.IsActive != nil || len(req.Roles) > 0) {
		utils.ApiError(c, http.StatusBadRequest, "Cannot change status or roles of protected account")
		return
	}

	if len(req.Roles) > 0 {
		actor, _, _, _ := auth.GetCurrentUser(c)
		err = h.roleService.UpdateUserWithRoles(uid, actor, &req)
	} else {
		avatar := profile.AvatarURL
		if req.AvatarURL != nil {
			avatar = *req.AvatarURL
		}
		_, err = h.authService.UpdateProfile(uid, &models.UpdateProfileRequest{
			Email: req.Email, DisplayName: req.DisplayName, AvatarURL: avatar,
		})
		if err == nil && req.IsActive != nil {
			err = h.authService.UpdateUserStatus(uid, *req.IsActive)
		}
	}
	if err != nil {
		writeRoleChangeError(c, err)
		return
	}

	// Get updated user profile
	updatedProfile, err := h.authService.GetProfile(uid)
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to get updated profile", err.Error())
		return
	}

	// Get updated roles
	roles, err := h.roleService.GetUserRoles(uid)
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to get updated roles", err.Error())
		return
	}

	response := gin.H{
		"id":              updatedProfile.ID,
		"username":        updatedProfile.Username,
		"email":           updatedProfile.Email,
		"display_name":    updatedProfile.DisplayName,
		"avatar_url":      updatedProfile.AvatarURL,
		"is_active":       updatedProfile.IsActive,
		"email_verified":  updatedProfile.EmailVerified,
		"last_login":      updatedProfile.LastLogin,
		"created_at":      updatedProfile.CreatedAt,
		"updated_at":      updatedProfile.UpdatedAt,
		"roles":           roles,
		"oauth_providers": updatedProfile.OAuthProviders,
	}

	utils.ApiSuccess(c, response, "User updated successfully")
}

// UpdateUserStatus updates user active status
func (h *UserManagementHandler) UpdateUserStatus(c *gin.Context) {
	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid user ID")
		return
	}

	var req struct {
		IsActive *bool `json:"is_active" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}

	err = h.authService.UpdateUserStatus(uint(userID), *req.IsActive)
	if errors.Is(err, store.ErrRoleConflict) {
		writeRoleChangeError(c, err)
		return
	}
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "cannot disable protected") || strings.Contains(err.Error(), "user not found") {
			status = http.StatusBadRequest
		}
		utils.ApiError(c, status, "Failed to update user status", err.Error())
		return
	}

	status := "activated"
	if !*req.IsActive {
		status = "deactivated"
	}

	utils.ApiSuccess(c, gin.H{
		"message":   "User " + status + " successfully",
		"user_id":   userID,
		"is_active": req.IsActive,
	}, "User status updated successfully")
}

// DeleteUser deletes a user (admin function)
func (h *UserManagementHandler) DeleteUser(c *gin.Context) {
	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid user ID")
		return
	}

	uid := uint(userID)

	// Prevent self-deletion
	currentUserID, exists := c.Get("userID")
	if exists {
		if cuid, ok := currentUserID.(uint); ok && cuid == uid {
			utils.ApiError(c, http.StatusBadRequest, "Cannot delete your own account")
			return
		}
	}

	// Check if user exists
	_, err = h.authService.GetProfile(uid)
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, "User not found", err.Error())
		return
	}

	// Delete user
	err = h.authService.DeleteUser(uid)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "cannot delete protected") || strings.Contains(err.Error(), "user not found") {
			status = http.StatusBadRequest
		}
		utils.ApiError(c, status, "Failed to delete user", err.Error())
		return
	}

	utils.ApiSuccess(c, gin.H{
		"message": "User deleted successfully",
		"user_id": userID,
	}, "User deleted successfully")
}
