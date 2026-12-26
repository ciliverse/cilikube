package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/yaml"
)

// BackupService stores namespace snapshots and restore approvals.
type BackupService struct{}

func NewBackupService() *BackupService { return &BackupService{} }

func (s *BackupService) db() error {
	if database.DB == nil {
		return fmt.Errorf("database is not initialized")
	}
	return nil
}

type SnapshotOptions struct {
	ClusterID      string
	Namespace      string
	CreatedBy      string
	IncludeSecrets bool
}

func (s *BackupService) Create(ctx context.Context, cs kubernetes.Interface, opts SnapshotOptions) (*models.ResourceBackup, error) {
	if err := s.db(); err != nil {
		return nil, err
	}
	ns := strings.TrimSpace(opts.Namespace)
	if ns == "" || ns == "all" || ns == "*" {
		return nil, fmt.Errorf("pick one namespace to snapshot")
	}
	manifest, count, err := snapshotNamespace(ctx, cs, ns, opts.IncludeSecrets)
	if err != nil {
		return nil, err
	}
	row := &models.ResourceBackup{
		ID:             uuid.NewString(),
		ClusterID:      opts.ClusterID,
		Namespace:      ns,
		Name:           fmt.Sprintf("%s-%s", ns, time.Now().UTC().Format("20060102-150405")),
		CreatedBy:      opts.CreatedBy,
		ResourceCount:  count,
		IncludeSecrets: opts.IncludeSecrets,
		Manifest:       manifest,
		CreatedAt:      time.Now().UTC(),
	}
	if err := database.DB.Create(row).Error; err != nil {
		return nil, err
	}
	row.Manifest = ""
	return row, nil
}

func (s *BackupService) List(clusterID string) ([]models.ResourceBackup, error) {
	if err := s.db(); err != nil {
		return nil, err
	}
	var rows []models.ResourceBackup
	q := database.DB.Omit("Manifest").Order("created_at desc").Limit(100)
	if strings.TrimSpace(clusterID) != "" {
		q = q.Where("cluster_id = ?", clusterID)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *BackupService) Get(id string) (*models.ResourceBackup, error) {
	if err := s.db(); err != nil {
		return nil, err
	}
	var row models.ResourceBackup
	if err := database.DB.First(&row, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *BackupService) RequestRestore(backupID, requestedBy string) (*models.ApprovalRequest, error) {
	row, err := s.Get(backupID)
	if err != nil {
		return nil, err
	}
	items, err := RestorePreview(row)
	if err != nil {
		return nil, err
	}
	req := &models.ApprovalRequest{
		Results:     items,
		ID:          uuid.NewString(),
		Kind:        "backup_restore",
		Status:      "pending",
		Title:       fmt.Sprintf("Restore %s (%s)", row.Name, row.Namespace),
		BackupID:    row.ID,
		ClusterID:   row.ClusterID,
		Namespace:   row.Namespace,
		RequestedBy: requestedBy,
		CreatedAt:   time.Now().UTC(),
	}
	if err := database.DB.Create(req).Error; err != nil {
		return nil, err
	}
	return req, nil
}

// SnapshotClusterForRestore refuses to apply a snapshot onto a different cluster
// than the one it was taken from. An empty requested id means the caller did not
// name a cluster, so the snapshot cluster is used.
func SnapshotClusterForRestore(requested, snapshot string) (string, error) {
	snapshot = strings.TrimSpace(snapshot)
	if snapshot == "" {
		return "", fmt.Errorf("snapshot has no cluster")
	}
	requested = strings.TrimSpace(requested)
	if requested != "" && requested != snapshot {
		return "", fmt.Errorf("this snapshot belongs to another cluster")
	}
	return snapshot, nil
}

func (s *BackupService) GetApproval(id string) (*models.ApprovalRequest, error) {
	if err := s.db(); err != nil {
		return nil, err
	}
	var req models.ApprovalRequest
	if err := database.DB.First(&req, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &req, nil
}

func (s *BackupService) ListApprovals() ([]models.ApprovalRequest, error) {
	if err := s.db(); err != nil {
		return nil, err
	}
	var rows []models.ApprovalRequest
	if err := database.DB.Order("created_at desc").Limit(100).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func snapshotNamespace(ctx context.Context, cs kubernetes.Interface, ns string, includeSecrets bool) (string, int, error) {
	var docs []string
	add := func(obj runtime.Object) error {
		doc, err := encodeResource(obj)
		if err != nil {
			return err
		}
		docs = append(docs, doc)
		return nil
	}
	deps, err := cs.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range deps.Items {
		if err := add(&deps.Items[i]); err != nil {
			return "", 0, err
		}
	}
	sets, err := cs.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range sets.Items {
		if err := add(&sets.Items[i]); err != nil {
			return "", 0, err
		}
	}
	daemons, err := cs.AppsV1().DaemonSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range daemons.Items {
		if err := add(&daemons.Items[i]); err != nil {
			return "", 0, err
		}
	}
	svcs, err := cs.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range svcs.Items {
		if err := add(&svcs.Items[i]); err != nil {
			return "", 0, err
		}
	}
	cms, err := cs.CoreV1().ConfigMaps(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range cms.Items {
		if err := add(&cms.Items[i]); err != nil {
			return "", 0, err
		}
	}
	ings, err := cs.NetworkingV1().Ingresses(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range ings.Items {
		if err := add(&ings.Items[i]); err != nil {
			return "", 0, err
		}
	}
	if includeSecrets {
		secrets, err := cs.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return "", 0, err
		}
		for i := range secrets.Items {
			if secrets.Items[i].Type == corev1.SecretTypeServiceAccountToken {
				continue
			}
			if err := add(&secrets.Items[i]); err != nil {
				return "", 0, err
			}
		}
	}
	return strings.Join(docs, "\n---\n"), len(docs), nil
}

func encodeResource(obj runtime.Object) (string, error) {
	// Typed list items from client-go usually omit TypeMeta.
	if gvk := obj.GetObjectKind().GroupVersionKind(); gvk.Kind == "" || gvk.Version == "" {
		kinds, _, err := scheme.Scheme.ObjectKinds(obj)
		if err != nil || len(kinds) == 0 {
			return "", fmt.Errorf("unknown snapshot resource type %T", obj)
		}
		obj = obj.DeepCopyObject()
		obj.GetObjectKind().SetGroupVersionKind(kinds[0])
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return "", err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	if meta, ok := doc["metadata"].(map[string]any); ok {
		for _, key := range []string{"managedFields", "resourceVersion", "uid", "generation", "creationTimestamp"} {
			delete(meta, key)
		}
	}
	delete(doc, "status")
	cleaned, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	out, err := yaml.JSONToYAML(cleaned)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func splitManifest(manifest string) []string {
	parts := strings.Split(manifest, "\n---\n")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" && part != "---" {
			out = append(out, part)
		}
	}
	return out
}
