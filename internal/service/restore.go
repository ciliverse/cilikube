package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"
)

// Limit restores to the namespaced types produced by snapshotNamespace.
var restoreResources = map[string]string{
	"apps/v1/Deployment": "deployments", "apps/v1/StatefulSet": "statefulsets",
	"apps/v1/DaemonSet": "daemonsets", "v1/Service": "services", "v1/ConfigMap": "configmaps",
	"v1/Secret": "secrets", "networking.k8s.io/v1/Ingress": "ingresses",
}

type restoreObject struct {
	item models.RestoreItem
	obj  *unstructured.Unstructured
	gvr  schema.GroupVersionResource
}

func restorePlan(row *models.ResourceBackup) ([]restoreObject, error) {
	docs := splitManifest(row.Manifest)
	if len(docs) == 0 || len(docs) != row.ResourceCount || row.Namespace == "" {
		return nil, fmt.Errorf("snapshot is empty or incomplete")
	}
	plan := make([]restoreObject, 0, len(docs))
	seen := map[string]bool{}
	for i, doc := range docs {
		raw, err := yaml.YAMLToJSON([]byte(doc))
		obj := &unstructured.Unstructured{}
		if err != nil || obj.UnmarshalJSON(raw) != nil {
			return nil, fmt.Errorf("invalid snapshot object %d, check apiVersion and kind", i+1)
		}
		key := obj.GetAPIVersion() + "/" + obj.GetKind()
		resource := restoreResources[key]
		identity := key + "/" + obj.GetName()
		if resource == "" || obj.GetNamespace() != row.Namespace || obj.GetName() == "" || seen[identity] {
			return nil, fmt.Errorf("unsupported, duplicate or out-of-scope snapshot object %d", i+1)
		}
		if obj.GetKind() == "Secret" && (!row.IncludeSecrets || obj.Object["type"] == "kubernetes.io/service-account-token") {
			return nil, fmt.Errorf("snapshot contains a disallowed Secret")
		}
		seen[identity] = true
		plan = append(plan, restoreObject{
			item: models.RestoreItem{Kind: obj.GetKind(), Name: obj.GetName(), APIVersion: obj.GetAPIVersion(), Status: "pending"},
			obj:  obj, gvr: obj.GroupVersionKind().GroupVersion().WithResource(resource),
		})
	}
	return plan, nil
}

func RestorePreview(row *models.ResourceBackup) ([]models.RestoreItem, error) {
	plan, err := restorePlan(row)
	if err != nil {
		return nil, err
	}
	items := make([]models.RestoreItem, len(plan))
	for i := range plan {
		items[i] = plan[i].item
	}
	return items, nil
}

func requireDecisionUpdate(q *gorm.DB) error {
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("approval is already being processed or has changed")
	}
	return nil
}

// A claim is conditional on the current status and run ID. A stalled run can
// only be taken over by an explicit retry after its per-object lease expires.
func (s *BackupService) Decide(ctx context.Context, id, status, decidedBy, reason string, dyn dynamic.Interface) error {
	req, err := s.GetApproval(id)
	if err != nil {
		return err
	}
	if req.Kind != "backup_restore" {
		return fmt.Errorf("unknown approval kind")
	}
	now := time.Now().UTC()
	claim := database.DB.Model(&models.ApprovalRequest{}).Where("id = ? AND status = ?", id, req.Status)
	switch status {
	case "approved", "rejected":
		if req.Status != "pending" {
			return fmt.Errorf("request is already %s", req.Status)
		}
	case "retry":
		if req.Status != "failed" && req.Status != "running" {
			return fmt.Errorf("request cannot be retried")
		}
		claim = claim.Where("run_id = ?", req.RunID)
		if req.Status == "running" {
			claim = claim.Where("lease_until < ?", now)
		}
	default:
		return fmt.Errorf("expected approved, rejected or retry")
	}
	req.DecidedAt, req.DecidedBy, req.Reason = &now, decidedBy, reason
	if status == "rejected" {
		req.Status = "rejected"
		return requireDecisionUpdate(claim.Select("status", "decided_at", "decided_by", "reason").Updates(req))
	}
	if dyn == nil {
		return fmt.Errorf("cluster client cannot apply manifests")
	}
	backup, err := s.Get(req.BackupID)
	if err != nil {
		return err
	}
	if req.ClusterID == "" || req.ClusterID != backup.ClusterID || req.Namespace != backup.Namespace {
		return fmt.Errorf("snapshot target does not match approval")
	}
	plan, err := restorePlan(backup)
	if err != nil {
		return err
	}
	previous := req.Results
	req.Results = make([]models.RestoreItem, len(plan))
	for i, entry := range plan {
		req.Results[i] = entry.item
		if i < len(previous) {
			old := previous[i]
			if old.Kind != entry.item.Kind || old.Name != entry.item.Name || old.APIVersion != entry.item.APIVersion {
				return fmt.Errorf("snapshot identity changed")
			}
			if status == "retry" && old.Status == "succeeded" {
				req.Results[i] = old
			}
		}
	}
	until := now.Add(2 * time.Minute)
	req.RunID, req.Status, req.LeaseUntil = uuid.NewString(), "running", &until
	if err := requireDecisionUpdate(claim.Select("status", "decided_at", "decided_by", "reason", "run_id", "lease_until", "results").Updates(req)); err != nil {
		return err
	}
	save := func() error {
		return requireDecisionUpdate(database.DB.Model(&models.ApprovalRequest{}).
			Where("id = ? AND status = ? AND run_id = ?", id, "running", req.RunID).
			Select("status", "lease_until", "results").Updates(req))
	}
	for i, entry := range plan {
		result := &req.Results[i]
		if result.Status == "succeeded" {
			continue
		}
		result.Status = "running"
		until = time.Now().UTC().Add(2 * time.Minute)
		if err := save(); err != nil {
			return err
		}
		itemCtx, cancel := context.WithTimeout(ctx, time.Minute)
		_, err = dyn.Resource(entry.gvr).Namespace(req.Namespace).Apply(itemCtx, entry.obj.GetName(), entry.obj, metav1.ApplyOptions{FieldManager: "cilikube-backup"})
		cancel()
		if err != nil {
			result.Status = "failed"
			// Never persist raw admission messages, which can echo Secret data.
			result.Reason = string(apierrors.ReasonForError(err))
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				result.Reason = "Interrupted"
			}
			req.Status, req.LeaseUntil = "failed", nil
			if saveErr := save(); saveErr != nil {
				return saveErr
			}
			return fmt.Errorf("restore stopped at %s/%s (%s)", result.Kind, result.Name, result.Reason)
		}
		result.Status = "succeeded"
		if err := save(); err != nil {
			return err
		}
	}
	req.Status, req.LeaseUntil = "approved", nil
	return save()
}
