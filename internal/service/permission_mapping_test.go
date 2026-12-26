package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLogicalPermissionsFromPoliciesFullAccess(t *testing.T) {
	policies := [][]string{
		{"admin", "/api/v1/*", "*"},
	}
	perms := logicalPermissionsFromPolicies(policies)
	assert.Equal(t, KnownLogicalPermissions(), perms)
}

func TestLogicalPermissionsFromPoliciesPartial(t *testing.T) {
	policies := [][]string{
		{"viewer", "/api/v1/pods/*", "GET"},
		{"viewer", "/api/v1/namespaces/*/pods/*", "GET"},
		{"viewer", "/api/v1/clusters/*", "GET"},
	}
	perms := logicalPermissionsFromPolicies(policies)
	assert.Contains(t, perms, "read:pods")
	assert.Contains(t, perms, "read:clusters")
	assert.NotContains(t, perms, "write:pods")
}

func TestPoliciesForLogicalPermission(t *testing.T) {
	policies, ok := policiesForLogicalPermission("admin:users")
	assert.True(t, ok)
	assert.NotEmpty(t, policies)

	_, ok = policiesForLogicalPermission("not:a:real:permission")
	assert.False(t, ok)
}

func TestSnapshotRoleAndInvalidEdit(t *testing.T) {
	e := newTestViewerEnforcer(t)
	p := NewPermissionService(nil, e)
	_, err := e.AddGroupingPolicy("user:7", "storage-ops")
	assert.NoError(t, err)
	assert.NoError(t, p.SetLogicalPermissionsForRole("storage-ops", []string{"write:volumesnapshots"}))
	assert.False(t, p.CanCreateSnapshot(7, "demo", "db"))
	names := []string{"read:compliance", "read:loghistory", "read:claimdiagnosis", "write:volumesnapshots"}
	assert.NoError(t, p.SetLogicalPermissionsForRole("storage-ops", names))
	assert.True(t, p.CanCreateSnapshot(7, "demo", "db"))
	assert.Error(t, p.SetLogicalPermissionsForRole("storage-ops", []string{"read:pv", "unknown"}))
	current, err := p.GetLogicalPermissionsForRole("storage-ops")
	assert.NoError(t, err)
	assert.ElementsMatch(t, names, current)
	assert.False(t, p.CanCreateSnapshot(1, "demo", "db"))
	assert.False(t, NewPermissionService(nil, nil).CanCreateSnapshot(7, "demo", "db"))
}
