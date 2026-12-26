package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDrillRequiresCurrentVolumeEvidence(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	d := RecoveryData{Kind: "upload", HasData: true, Claim: "db", ClaimUID: "original", Identity: "matched"}
	p := RecoveryPoint{Phase: "Completed", CompletedAt: &now, Volumes: []RecoveryData{d}}
	require.True(t, p.eligible("db", "original", now))
	require.False(t, p.eligible("db", "other", now))
	for _, change := range []func(*RecoveryPoint){
		func(p *RecoveryPoint) { p.Volumes = nil },
		func(p *RecoveryPoint) { p.Volumes = append(p.Volumes, d) },
		func(p *RecoveryPoint) { p.Volumes[0].Identity = "replaced" },
		func(p *RecoveryPoint) { p.Volumes[0].Identity = "unknown" },
		func(p *RecoveryPoint) { p.Volumes[0].HasData = false },
		func(p *RecoveryPoint) { p.Volumes[0].Kind = "files" },
		func(p *RecoveryPoint) { p.CompletedAt = nil },
		func(p *RecoveryPoint) { p.CompletedAt = &later },
		func(p *RecoveryPoint) { p.ExpiresAt = &now },
		func(p *RecoveryPoint) { p.Phase = "PartiallyFailed" },
	} {
		altered := p
		altered.Volumes = []RecoveryData{d}
		change(&altered)
		require.False(t, altered.eligible("db", "original", now))
	}
}

func TestRecoveryProjectionExcludesOutOfScopeAndUntrustedPhases(t *testing.T) {
	item := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"includedNamespaces": []any{"default", "shop"}, "excludedNamespaces": []any{"shop"}},
		"status": map[string]any{"phase": "sensitive-error-text"}}}
	require.True(t, backupIncludes(item, "default"))
	require.False(t, backupIncludes(item, "other"))
	require.False(t, backupIncludes(item, "shop"))
	require.Equal(t, "Unknown", recoveryPhase(item))
}
