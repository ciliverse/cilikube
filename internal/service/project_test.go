package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kt "k8s.io/client-go/testing"
)

type projectDiscovery struct{ discovery.DiscoveryInterface }

func (projectDiscovery) ServerPreferredNamespacedResources() ([]*metav1.APIResourceList, error) {
	return []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Namespaced: true, Verbs: []string{"list"}}}}}, nil
}

func setupProject(t *testing.T) (ProjectService, *fake.Clientset, store.Project, AllocationInput) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "project.db")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	require.NoError(t, db.AutoMigrate(&store.OIDCRule{}, &store.Cluster{}, &store.Project{}, &store.Team{}, &store.TeamMember{}, &store.ProjectMember{}, &store.ProjectNamespace{}, &store.Confirmation{}, &store.User{}, &store.ScopeLock{}))
	require.NoError(t, db.Create(&store.Cluster{ID: "test", Name: "fixture", KubeconfigData: []byte("fixture")}).Error)
	cs := fake.NewSimpleClientset()
	cs.PrependReactor("create", "*", func(a kt.Action) (bool, runtime.Object, error) {
		obj := a.(kt.CreateAction).GetObject().(metav1.Object)
		obj.SetUID(types.UID(uuid.NewString()))
		obj.SetResourceVersion("1")
		return false, nil, nil
	})
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	cl := &k8s.Client{Clientset: cs, DynamicClient: dynamicfake.NewSimpleDynamicClient(scheme), DiscoveryClient: projectDiscovery{}, Config: &rest.Config{Host: "https://isolated.invalid"}}
	svc := ProjectService{DB: db, Client: func(id string) (*k8s.Client, error) { return cl, nil }}
	team, err := svc.CreateTeam(t.Context(), "业务研发")
	require.NoError(t, err)
	b := store.Budget{CPUMilli: 2000, MemoryMi: 2048, StorageGi: 20, Pods: 20}
	project, err := svc.Save(t.Context(), "", ProjectInput{Name: "Testing", Budget: b, TeamID: team.ID})
	require.NoError(t, err)
	return svc, cs, project, AllocationInput{Namespace: "isolated", ClusterID: "test", Allocation: b}
}

func TestProjectCompensation(t *testing.T) {
	for _, tc := range []struct {
		fail  string
		adopt bool
	}{{"resourcequotas", false}, {"limitranges", false}, {"limitranges", true}} {
		t.Run(tc.fail, func(t *testing.T) {
			ctx := t.Context()
			s, cs, p, in := setupProject(t)
			if tc.adopt {
				in.Adopt = true
				_, err := cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: in.Namespace}}, metav1.CreateOptions{})
				require.NoError(t, err)
			}
			cs.PrependReactor("create", tc.fail, func(kt.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: tc.fail}, projectResource, errors.New("test rejection"))
			})
			preview, err := s.Preview(ctx, 1, p.ID, in)
			require.NoError(t, err)
			_, err = s.Confirm(ctx, 1, p.ID, in.ClusterID, preview.Ticket)
			require.ErrorIs(t, err, ErrInitialization)
			rows, err := s.List(ctx, 1, true, p.ID)
			require.NoError(t, err)
			require.Equal(t, 0, rows[0].Count)
			_, err = cs.CoreV1().Namespaces().Get(ctx, in.Namespace, metav1.GetOptions{})
			if tc.adopt {
				require.NoError(t, err)
			} else {
				require.True(t, apierrors.IsNotFound(err))
			}
			_, err = cs.CoreV1().ResourceQuotas(in.Namespace).Get(ctx, projectResource, metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err))
			for _, a := range cs.Actions() {
				if a.GetVerb() != "delete" {
					continue
				}
				guard := a.(kt.DeleteAction).GetDeleteOptions().Preconditions
				require.NotNil(t, guard)
				require.NotEmpty(t, *guard.UID)
				require.NotEmpty(t, *guard.ResourceVersion)
				if tc.adopt {
					require.NotEqual(t, "namespaces", a.GetResource().Resource)
				}
			}
		})
	}
}

func TestProjectUnknownResultAndRecovery(t *testing.T) {
	s, cs, p, in := setupProject(t)
	ctx := t.Context()
	cs.PrependReactor("create", "limitranges", func(a kt.Action) (bool, runtime.Object, error) {
		// Simulate the server committing the write before a connection loss.
		o := a.(kt.CreateAction).GetObject()
		o.(*corev1.LimitRange).UID = "accepted"
		require.NoError(t, cs.Tracker().Create(a.GetResource(), o, a.GetNamespace()))
		return true, nil, context.DeadlineExceeded
	})
	preview, err := s.Preview(ctx, 1, p.ID, in)
	require.NoError(t, err)
	row, err := s.Confirm(ctx, 1, p.ID, in.ClusterID, preview.Ticket)
	require.ErrorIs(t, err, ErrReview)
	require.Equal(t, "review", row.State)
	in.Namespace = "another"
	_, err = s.Preview(ctx, 1, p.ID, in)
	require.ErrorIs(t, err, ErrBudgetExceeded)
	active, err := s.Reconcile(ctx, p.ID, row.ID, row.Namespace, false)
	require.NoError(t, err)
	require.Equal(t, "active", active.State)
	require.Equal(t, "accepted", active.LimitUID)
	grant := store.AccessGrant{Namespace: row.Namespace, NamespaceUID: row.NamespaceUID, ClusterID: in.ClusterID, ProjectID: p.ID, ScopeRole: "viewer"}
	d := AccessDecision{Grants: []store.AccessGrant{grant}, valid: s.scopeCheck(ctx)}
	require.True(t, d.AllowsNamespace(in.ClusterID, row.Namespace))
	require.False(t, d.AllowsEdit(in.ClusterID, row.Namespace))
	require.NoError(t, cs.CoreV1().Namespaces().Delete(ctx, row.Namespace, metav1.DeleteOptions{}))
	_, err = cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: row.Namespace}}, metav1.CreateOptions{})
	require.NoError(t, err)
	d.valid = s.scopeCheck(ctx)
	require.False(t, d.AllowsNamespace(in.ClusterID, row.Namespace))
	require.Empty(t, d.Snapshot().Grants)
	_, err = s.Reconcile(ctx, p.ID, row.ID, row.Namespace, true)
	require.NoError(t, err)
	_, err = cs.CoreV1().Namespaces().Get(ctx, row.Namespace, metav1.GetOptions{})
	require.NoError(t, err)
}

func TestProjectReservationStaleness(t *testing.T) {
	s, _, p, in := setupProject(t)
	ctx := t.Context()
	preview, err := s.Preview(ctx, 1, p.ID, in)
	require.NoError(t, err)
	_, err = s.Save(ctx, p.ID, ProjectInput{Name: p.Name, TeamID: p.TeamID, Budget: p.Budget, Revision: p.Revision})
	require.NoError(t, err)
	_, err = s.Confirm(ctx, 1, p.ID, in.ClusterID, preview.Ticket)
	require.ErrorIs(t, err, ErrProjectChanged)
	preview, err = s.Preview(ctx, 1, p.ID, in)
	require.NoError(t, err)
	row, err := s.reserve(ctx, 1, preview.Plan)
	require.NoError(t, err)
	_, err = s.Reconcile(ctx, p.ID, row.ID, in.Namespace, true)
	require.ErrorIs(t, err, ErrProjectBusy)
	require.NoError(t, s.DB.Model(&row).UpdateColumn("updated_at", time.Now().Add(-3*time.Minute)).Error)
	_, err = s.Reconcile(ctx, p.ID, row.ID, in.Namespace, true)
	require.NoError(t, err)
}

func TestProjectRetryMissingLimitRange(t *testing.T) {
	s, cs, p, in := setupProject(t)
	ctx := t.Context()
	reject := true
	cs.PrependReactor("create", "limitranges", func(kt.Action) (bool, runtime.Object, error) {
		if reject {
			return true, nil, context.DeadlineExceeded
		}
		return false, nil, nil
	})
	preview, err := s.Preview(ctx, 1, p.ID, in)
	require.NoError(t, err)
	row, err := s.Confirm(ctx, 1, p.ID, in.ClusterID, preview.Ticket)
	require.ErrorIs(t, err, ErrReview)
	reject = false
	updated, err := s.Retry(ctx, p.ID, row.ID, row.Namespace)
	require.NoError(t, err)
	require.Equal(t, row.QuotaUID, updated.QuotaUID)
	require.NotEmpty(t, updated.LimitUID)
	require.Equal(t, "active", updated.State)
	_, err = s.Retry(ctx, p.ID, row.ID, row.Namespace)
	require.ErrorIs(t, err, ErrProjectBusy)
}
