package service

import (
	"context"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestScopedEventsBeforeLimit(t *testing.T) {
	for _, cluster := range []string{"blue", "green"} {
		event := func(ns string, ts int64) *corev1.Event {
			return &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: cluster, Namespace: ns},
				LastTimestamp: metav1.NewTime(time.Unix(ts, 0)), InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "web", Namespace: ns}}
		}
		cs := fake.NewSimpleClientset(event("prod", 20), event("dev", 10))
		svc := NewEventService(cs, func(ns string) bool { return ns == "dev" })
		ctx := context.Background()
		list, err := svc.ListEvents(ctx, models.EventListRequest{Limit: 1})
		require.NoError(t, err)
		require.Equal(t, 1, list.Total)
		require.Len(t, list.Events, 1)
		require.Equal(t, cluster, list.Events[0].Name)
		require.Equal(t, "dev", list.Events[0].Namespace)
		related, err := svc.GetEventsByObject(ctx, "", "Pod", "web")
		require.NoError(t, err)
		require.Equal(t, list.Events, related)
		recent, err := svc.GetRecentEvents(ctx, "", 1)
		require.NoError(t, err)
		require.Equal(t, list.Events, recent)
	}
}
