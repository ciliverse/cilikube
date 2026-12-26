package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ControlRevision struct {
	ID             int `gorm:"primaryKey;autoIncrement:false"`
	PolicyVersion  int64
	ClusterVersion int64
	ActiveCluster  string
}

// Install after Casbin's own migration and under the bootstrap advisory lock.
// Triggers participate in the original transaction and a rollback produces no
// notification. This also covers writes through the Casbin GORM adapter.
func (c *Coordinator) InstallRevisions() error {
	if c.DB.Dialector.Name() != "postgres" {
		return errors.New("replication requires PostgreSQL")
	}
	return c.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ControlRevision{ID: 1, PolicyVersion: 1, ClusterVersion: 1}).Error; err != nil {
			return err
		}
		for _, sql := range []string{
			`CREATE OR REPLACE FUNCTION ck_config_revision() RETURNS trigger LANGUAGE plpgsql AS $$
  BEGIN
    IF TG_TABLE_NAME = 'clusters' THEN
      UPDATE control_revisions SET cluster_version=cluster_version+1 WHERE id=1;
    ELSE
      UPDATE control_revisions SET policy_version=policy_version+1 WHERE id=1;
    END IF;
    RETURN NULL;
  END $$`,
			`CREATE OR REPLACE TRIGGER ck_update_cluster_revision AFTER INSERT OR UPDATE OR DELETE ON clusters FOR EACH ROW EXECUTE FUNCTION ck_config_revision()`,
			`CREATE OR REPLACE TRIGGER ck_clear_cluster_revision AFTER TRUNCATE ON clusters FOR EACH STATEMENT EXECUTE FUNCTION ck_config_revision()`,
			`CREATE OR REPLACE TRIGGER ck_update_policy_revision AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON casbin_rule FOR EACH STATEMENT EXECUTE FUNCTION ck_config_revision()`,
		} {
			if err := tx.Exec(sql).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (c *Coordinator) Snapshot(ctx context.Context) (ControlRevision, error) {
	var row ControlRevision
	err := c.DB.WithContext(ctx).First(&row, 1).Error
	return row, err
}
func (c *Coordinator) SetActiveCluster(ctx context.Context, id string) error {
	return c.DB.WithContext(ctx).Model(&ControlRevision{}).Where("id = ?", 1).Updates(map[string]any{"active_cluster": id, "cluster_version": gorm.Expr("cluster_version+1")}).Error
}

const ReplicaTTL = 25 * time.Second

var ErrReplicaConflict = errors.New("HA deployment configuration differs from a live replica")

func (c *Coordinator) Register(ctx context.Context, version, tag string) error {
	db := c.DB.WithContext(ctx)
	return db.Transaction(func(tx *gorm.DB) error {
		// Serialize registration even when the process isn't using the startup lock.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&ControlRevision{}, 1).Error; err != nil {
			return err
		}
		now, err := DatabaseTime(tx)
		if err != nil {
			return err
		}
		var others int64
		if err = tx.Model(&Replica{}).Where("seen_at > ? AND config_tag <> ?", now.Add(-ReplicaTTL), tag).Count(&others).Error; err != nil {
			return err
		}
		if others != 0 {
			return ErrReplicaConflict
		}
		if err = tx.Where("seen_at <= ?", now.Add(-24*time.Hour)).Delete(&Replica{}).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Replica{ID: c.Owner, ConfigTag: tag, Version: version, StartedAt: now, SeenAt: now}).Error
	})
}

// A stale server must not resume serving after a configuration change.
func (c *Coordinator) Heartbeat(ctx context.Context, tag string, revision ControlRevision) error {
	db := c.DB.WithContext(ctx)
	now, err := DatabaseTime(db)
	if err != nil {
		return err
	}
	q := db.Model(&Replica{}).Where("id = ? AND config_tag = ? AND seen_at > ?", c.Owner, tag, now.Add(-ReplicaTTL)).UpdateColumns(map[string]any{"seen_at": now, "policy_version": revision.PolicyVersion, "cluster_version": revision.ClusterVersion})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return ErrReplicaConflict
	}
	return nil
}

func (c *Coordinator) Retire(ctx context.Context) error {
	return c.DB.WithContext(ctx).Delete(&Replica{}, "id = ?", c.Owner).Error
}
