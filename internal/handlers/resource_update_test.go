package handlers

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestValidateUpdateTarget(t *testing.T) {
	obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "dev", Name: "app", UID: "x", ResourceVersion: "42"}}
	require.NoError(t, validateUpdateTarget(obj, "dev", "app"))
	require.Error(t, validateUpdateTarget(obj, "other", "app"))
	require.Error(t, validateUpdateTarget(obj, "dev", "other"))
	require.Error(t, validateUpdateTarget((*corev1.ConfigMap)(nil), "dev", "app"))
	obj.ResourceVersion = ""
	require.Error(t, validateUpdateTarget(obj, "dev", "app"))
	obj.ResourceVersion = "42"
	obj.UID = ""
	require.Error(t, validateUpdateTarget(obj, "dev", "app"))
}
