package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestFilterResourceList(t *testing.T) {
	remaining := int64(25)
	original := &corev1.PodList{
		ListMeta: metav1.ListMeta{ResourceVersion: "3", RemainingItemCount: &remaining},
		Items: []corev1.Pod{
			{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "prod"}},
			{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "dev"}},
		},
	}
	allow := func(s string) bool { return s == "dev" }
	result, err := filterResourceList(original, false, allow)
	require.NoError(t, err)
	pods := result.(*corev1.PodList)
	require.Len(t, pods.Items, 1)
	require.Equal(t, "dev", pods.Items[0].Namespace)
	require.Equal(t, "3", pods.ResourceVersion)
	require.Nil(t, pods.RemainingItemCount)
	require.Len(t, original.Items, 2)
	require.NotNil(t, original.RemainingItemCount)
	names, err := filterResourceList(&corev1.NamespaceList{Items: []corev1.Namespace{
		{ObjectMeta: metav1.ObjectMeta{Name: "prod"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "dev"}},
	}}, true, allow)
	require.NoError(t, err)
	require.Len(t, names.(*corev1.NamespaceList).Items, 1)
	require.Equal(t, "dev", names.(*corev1.NamespaceList).Items[0].Name)
}

func TestResourceErrorCode(t *testing.T) {
	resource := schema.GroupResource{Resource: "pods"}
	err := errors.New("operation failed")
	require.Equal(t, 403, resourceErrorCode(apierrors.NewForbidden(resource, "web", err)))
	require.Equal(t, 404, resourceErrorCode(apierrors.NewNotFound(resource, "web")))
	require.Equal(t, 409, resourceErrorCode(apierrors.NewConflict(resource, "web", err)))
	require.Equal(t, 504, resourceErrorCode(context.DeadlineExceeded))
	require.Equal(t, 500, resourceErrorCode(err))
}
