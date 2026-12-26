package store

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// UserEntry is the administrator directory projection. Do not load password,
// second factor or identity provider credentials to list accounts.
type UserEntry struct {
	ID            uint       `json:"id"`
	Username      string     `json:"username"`
	Email         string     `json:"email"`
	AuthSource    string     `json:"auth_source"`
	DisplayName   string     `json:"display_name"`
	AvatarURL     string     `json:"avatar_url"`
	IsActive      bool       `json:"is_active"`
	EmailVerified bool       `json:"email_verified"`
	LastLogin     *time.Time `json:"last_login"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Roles         []string   `json:"roles" gorm:"-"`
}

type UserQuery struct {
	Offset, Limit int
	Search        string
	Active        *bool
}

// Apply filters before both count and pagination. Fetch all memberships for
// the page together, even when each user has multiple custom roles.
func (s *DatabaseStore) UserDirectory(q UserQuery) ([]UserEntry, int64, error) {
	query := s.db.Model(&User{})
	if q.Active != nil {
		query = query.Where("is_active = ?", *q.Active)
	}
	if q.Search != "" {
		escape := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
		pattern := "%" + escape.Replace(strings.ToLower(q.Search)) + "%"
		query = query.Where("(LOWER(username) LIKE ? ESCAPE '!' OR LOWER(email) LIKE ? ESCAPE '!' OR LOWER(display_name) LIKE ? ESCAPE '!')", pattern, pattern, pattern)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	users := []UserEntry{}
	if int64(q.Offset) >= total {
		return users, total, nil
	}
	err := query.Select("id, username, email, auth_source, display_name, avatar_url, is_active, email_verified, last_login, created_at, updated_at").
		Order("id DESC").Offset(q.Offset).Limit(q.Limit).Find(&users).Error
	if err != nil || len(users) == 0 {
		return users, total, err
	}
	ids := make([]uint, len(users))
	byID := make(map[uint]*UserEntry, len(users))
	for i := range users {
		users[i].Roles = []string{}
		ids[i] = users[i].ID
		byID[users[i].ID] = &users[i]
	}
	var memberships []struct {
		UserID uint
		Name   string
	}
	err = s.db.Table("user_roles").Select("user_roles.user_id, roles.name").
		Joins("JOIN roles ON roles.id = user_roles.role_id").
		Where("user_roles.user_id IN ?", ids).Order("roles.name").Scan(&memberships).Error
	if err != nil {
		return nil, 0, err
	}
	for _, m := range memberships {
		u := byID[m.UserID]
		u.Roles = append(u.Roles, m.Name)
	}
	return users, total, nil
}

func (s *MemoryStore) UserDirectory(q UserQuery) ([]UserEntry, int64, error) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	search := strings.ToLower(q.Search)
	users := make([]*User, 0, len(s.users))
	for _, user := range s.users {
		if q.Active != nil && user.IsActive != *q.Active {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(user.Username), search) &&
			!strings.Contains(strings.ToLower(user.Email), search) && !strings.Contains(strings.ToLower(user.DisplayName), search) {
			continue
		}
		users = append(users, user)
	}
	slices.SortFunc(users, func(a, b *User) int { return cmp.Compare(b.ID, a.ID) })
	total := int64(len(users))
	result := []UserEntry{}
	if q.Offset >= len(users) {
		return result, total, nil
	}
	for _, user := range users[q.Offset:min(q.Offset+q.Limit, len(users))] {
		names := []string{}
		for _, id := range s.userRoles[user.ID] {
			if role := s.roles[id]; role != nil {
				names = append(names, role.Name)
			}
		}
		slices.Sort(names)
		result = append(result, UserEntry{
			ID: user.ID, Username: user.Username, Email: user.Email, AuthSource: user.AuthSource,
			DisplayName: user.DisplayName, AvatarURL: user.AvatarURL, IsActive: user.IsActive,
			EmailVerified: user.EmailVerified, LastLogin: user.LastLoginAt, Roles: names,
			CreatedAt: user.CreatedAt, UpdatedAt: user.UpdatedAt,
		})
	}
	return result, total, nil
}
