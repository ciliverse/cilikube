package service

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrProjectInvalid = errors.New("invalid project, member or allocation")
	ErrProjectChanged = errors.New("project or namespace changed; refresh before retrying")
	ErrBudgetExceeded = errors.New("project budget exceeded")
	ErrProjectBusy    = errors.New("project or team still has dependent resources")
	ErrInitialization = errors.New("namespace initialization failed and changes were compensated")
	ErrReview         = errors.New("operation needs review; reservation retained")
	ErrProjectCluster = errors.New("cluster unavailable or insufficient Kubernetes access")
)

type ProjectService struct {
	DB     *gorm.DB
	Client func(string) (*k8s.Client, error)
}

type ProjectSummary struct {
	store.Project
	TeamName  string       `json:"teamName"`
	Role      string       `json:"role"`
	Allocated store.Budget `json:"allocated"`
	Count     int          `json:"namespaceCount"`
	Pending   int          `json:"pending"`
}

type MemberView struct {
	UserID   uint   `json:"userId"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Source   string `json:"source"`
}

type TeamView struct {
	store.Team
	Members []MemberView `json:"members"`
}

type ProjectInput struct {
	Name     string       `json:"name"`
	TeamID   string       `json:"teamId"`
	Budget   store.Budget `json:"budget"`
	Revision int64        `json:"revision,omitempty"`
}

func projectName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 80 && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (s ProjectService) Teams(ctx context.Context) ([]TeamView, error) {
	db := s.DB.WithContext(ctx)
	teams := []store.Team{}
	if err := db.Order("name").Find(&teams).Error; err != nil {
		return nil, err
	}
	var members []struct {
		MemberView
		TeamID string
	}
	if err := db.Table("team_members m").Select("m.team_id, m.user_id, u.username, m.role, 'team' AS source").
		Joins("JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL").Order("u.username").Scan(&members).Error; err != nil {
		return nil, err
	}
	byTeam := map[string][]MemberView{}
	for _, m := range members {
		byTeam[m.TeamID] = append(byTeam[m.TeamID], m.MemberView)
	}
	out := make([]TeamView, 0, len(teams))
	for _, team := range teams {
		out = append(out, TeamView{team, append([]MemberView{}, byTeam[team.ID]...)})
	}
	return out, nil
}

func (s ProjectService) CreateTeam(ctx context.Context, name string) (store.Team, error) {
	if !projectName(name) {
		return store.Team{}, ErrProjectInvalid
	}
	team := store.Team{ID: uuid.NewString(), Name: name}
	q := s.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&team)
	if q.Error != nil {
		return store.Team{}, q.Error
	}
	if q.RowsAffected != 1 {
		return store.Team{}, ErrProjectChanged
	}
	return team, nil
}

func lockTeam(tx *gorm.DB, id string) error {
	// A write before any read also serializes competing SQLite writers.
	q := tx.Model(&store.Team{}).Where("id = ?", id).UpdateColumn("name", gorm.Expr("name"))
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (s ProjectService) DeleteTeam(ctx context.Context, id string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTeam(tx, id); err != nil {
			return err
		}
		for _, model := range []any{&store.Project{}, &store.TeamMember{}} {
			var n int64
			if err := tx.Model(model).Where("team_id=?", id).Count(&n).Error; err != nil {
				return err
			}
			if n != 0 {
				return ErrProjectBusy
			}
		}
		return tx.Delete(&store.Team{}, "id=?", id).Error
	})
}

func (s ProjectService) SetTeamMember(ctx context.Context, id, username, role string) error {
	if username == "" || (role != "viewer" && role != "editor") {
		return ErrProjectInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTeam(tx, id); err != nil {
			return err
		}
		var user store.User
		if err := tx.Select("id").Where("username=? AND is_active=? AND deleted_at IS NULL", username, true).First(&user).Error; err != nil {
			return err
		}
		if err := store.RestrictUser(tx, user.ID); err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "team_id"}, {Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"role"})}).Create(&store.TeamMember{TeamID: id, UserID: user.ID, Role: role}).Error
	})
}

func (s ProjectService) RemoveTeamMember(ctx context.Context, id string, uid uint) error {
	if uid == 0 {
		return ErrProjectInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTeam(tx, id); err != nil {
			return err
		}
		q := tx.Delete(&store.TeamMember{}, "team_id=? AND user_id=?", id, uid)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return store.RestrictUser(tx, uid)
	})
}

func projectsFor(db *gorm.DB, uid uint, admin bool) *gorm.DB {
	q := db.Model(&store.Project{})
	if admin {
		return q
	}
	return q.Where("(projects.team_id IN (?) OR projects.id IN (?))",
		db.Model(&store.TeamMember{}).Select("team_id").Where("user_id=?", uid),
		db.Model(&store.ProjectMember{}).Select("project_id").Where("user_id=?", uid))
}

func (s ProjectService) List(ctx context.Context, uid uint, admin bool, id string) ([]ProjectSummary, error) {
	db := s.DB.WithContext(ctx)
	query := projectsFor(db, uid, admin)
	if id != "" {
		query = query.Where("projects.id=?", id)
	}
	var results []ProjectSummary
	// Group the allocations before joining memberships to avoid counting
	// a namespace twice when a user belongs via both team and SSO.
	totals := db.Model(&store.ProjectNamespace{}).Select(`project_id,COUNT(*) AS ns_count,
        SUM(cpu_milli) AS total_cpu,SUM(memory_mi) AS total_mem,SUM(storage_gi) AS total_storage,SUM(pods) AS total_pods,
        SUM(CASE WHEN state='active' THEN 0 ELSE 1 END) AS pending`).Group("project_id")
	type row struct {
		store.Project
		TeamName                          string
		Role                              string
		TotalCPU                          int64 `gorm:"column:total_cpu"`
		TotalMem, TotalStorage, TotalPods int64
		NSCount                           int `gorm:"column:ns_count"`
		Pending                           int
	}
	var rows []row
	err := query.Select(`projects.*, t.name AS team_name, a.total_cpu, a.total_mem, a.total_storage, a.total_pods, a.ns_count, a.pending,
        CASE WHEN EXISTS (SELECT 1 FROM team_members m WHERE m.user_id=? AND m.team_id=t.id AND m.role='editor')
          OR EXISTS (SELECT 1 FROM project_members m WHERE m.user_id=? AND m.project_id=projects.id AND m.role='editor')
          THEN 'editor' ELSE 'viewer' END AS role`, uid, uid).
		Joins("JOIN teams t ON t.id=projects.team_id").Joins("LEFT JOIN (?) a ON projects.id=a.project_id", totals).
		Order("projects.name").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	results = make([]ProjectSummary, 0, len(rows))
	for _, r := range rows {
		if admin {
			r.Role = "admin"
		}
		results = append(results, ProjectSummary{Project: r.Project, TeamName: r.TeamName, Role: r.Role,
			Allocated: store.Budget{CPUMilli: r.TotalCPU, MemoryMi: r.TotalMem, StorageGi: r.TotalStorage, Pods: r.TotalPods}, Count: r.NSCount, Pending: r.Pending})
	}
	if id != "" && len(results) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return results, nil
}

func (s ProjectService) Save(ctx context.Context, id string, in ProjectInput) (store.Project, error) {
	if !projectName(in.Name) || !in.Budget.Valid() || uuid.Validate(in.TeamID) != nil {
		return store.Project{}, ErrProjectInvalid
	}
	p := store.Project{ID: id, Name: in.Name, TeamID: in.TeamID, Budget: in.Budget, Revision: in.Revision + 1}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id == "" {
			if in.Revision != 0 {
				return ErrProjectInvalid
			}
			if err := lockTeam(tx, p.TeamID); err != nil {
				return err
			}
			p.ID = uuid.NewString()
			q := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&p)
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected != 1 {
				return ErrProjectChanged
			}
			return nil
		}
		if in.Revision < 1 {
			return ErrProjectInvalid
		}
		current, allocated, err := lockProject(tx, id, in.Revision)
		if err != nil {
			return err
		}
		if !p.Budget.Covers(allocated) {
			return ErrBudgetExceeded
		}
		// Transferring all namespaces to a different tenant is intentionally
		// separate from editing amounts or the display name.
		if p.TeamID != current.TeamID {
			return ErrProjectInvalid
		}
		var n int64
		if err = tx.Model(&store.Project{}).Where("name=? AND id<>?", p.Name, id).Count(&n).Error; err != nil {
			return err
		}
		if n != 0 {
			return ErrProjectChanged
		}
		if err = tx.Model(&current).Select("name", "cpu_milli", "memory_mi", "storage_gi", "pods", "revision", "updated_at").Updates(&p).Error; err != nil {
			return err
		}
		return tx.First(&p, "id=?", id).Error
	})
	return p, err
}

func lockProject(tx *gorm.DB, id string, revision int64) (store.Project, store.Budget, error) {
	var p store.Project
	var allocated store.Budget
	q := tx.Model(&store.Project{}).Where("id=? AND revision=?", id, revision).UpdateColumn("revision", gorm.Expr("revision"))
	if q.Error != nil {
		return p, allocated, q.Error
	}
	if q.RowsAffected != 1 {
		return p, allocated, ErrProjectChanged
	}
	if err := tx.First(&p, "id=?", id).Error; err != nil {
		return p, allocated, err
	}
	err := tx.Model(&store.ProjectNamespace{}).Select("SUM(cpu_milli) AS cpu_milli,SUM(memory_mi) AS memory_mi,SUM(storage_gi) AS storage_gi,SUM(pods) AS pods").Where("project_id=?", id).Scan(&allocated).Error
	return p, allocated, err
}

func (s ProjectService) Delete(ctx context.Context, id string, revision int64) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, allocated, err := lockProject(tx, id, revision)
		if err != nil {
			return err
		}
		if allocated.Pods > 0 {
			return ErrProjectBusy
		}
		var n int64
		if err = tx.Model(&store.ProjectMember{}).Where("project_id=?", id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrProjectBusy
		}
		if err = tx.Model(&store.OIDCRule{}).Where("project_id=?", id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrProjectBusy
		}
		return tx.Delete(&store.Project{}, "id=?", id).Error
	})
}
