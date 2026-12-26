package handlers

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/stretchr/testify/require"
)

func TestClaimPreviewIsScopedSingleUse(t *testing.T) {
	h := NewClaimHandler(nil, nil)
	target := claimTarget{1, "a", "shop", "db", &k8s.Client{}}
	now := time.Now()
	plan := service.SnapshotPlan{Driver: "test"}
	ticket, expires := h.issue(target, plan, now)
	require.NotEmpty(t, ticket)
	for _, other := range []claimTarget{
		{2, "a", "shop", "db", target.client}, {1, "b", "shop", "db", target.client},
		{1, "a", "other", "db", target.client}, {1, "a", "shop", "other", target.client}, {1, "a", "shop", "db", &k8s.Client{}},
	} {
		_, ok := h.take(other, ticket, now)
		require.False(t, ok)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if received, ok := h.take(target, ticket, now); ok && received == plan {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, wins.Load())
	ticket, _ = h.issue(target, plan, now)
	_, ok := h.take(target, ticket, expires)
	require.False(t, ok)
	for range 32 {
		h.issue(target, plan, now)
	}
	ticket, _ = h.issue(target, plan, now)
	require.Empty(t, ticket)
	ticket, _ = h.issue(target, plan, expires)
	require.NotEmpty(t, ticket)
}
