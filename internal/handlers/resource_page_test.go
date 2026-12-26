package handlers

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestResourcePageTenThousand(t *testing.T) {
	calls := 0
	load := func(token string) (runtime.Object, error) {
		calls++
		start, _ := strconv.Atoi(token)
		left := int64(10000 - start - 100)
		list := &corev1.PodList{ListMeta: metav1.ListMeta{ResourceVersion: "v1", RemainingItemCount: &left}}
		if left > 0 {
			list.Continue = strconv.Itoa(start + 100)
		}
		for i := start; i < start+100; i++ {
			ns := "dev"
			if i%2 == 0 {
				ns = "restricted"
			}
			list.Items = append(list.Items, corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "app-" + strconv.Itoa(i), Annotations: map[string]string{"internal": "hidden"}}})
		}
		return list, nil
	}
	first, err := readResourcePage(load, "", "pods", pageFilter{})
	require.NoError(t, err)
	require.Len(t, first.Items, 100)
	require.Equal(t, 1, calls)
	require.Equal(t, int64(9900), *first.Metadata.RemainingItemCount)
	require.Equal(t, "100", first.Metadata.Continue)
	require.Len(t, first.Budgets, 100)
	calls = 0
	token := ""
	for {
		page, err := readResourcePage(load, token, "pods", pageFilter{
			needle: "app-999", namesOnly: true, allow: func(ns string) bool { return ns == "dev" },
		})
		require.NoError(t, err)
		require.Nil(t, page.Metadata.RemainingItemCount)
		require.Nil(t, page.Budgets)
		for _, row := range page.Items {
			data, err := json.Marshal(row)
			require.NoError(t, err)
			require.NotContains(t, string(data), "restricted")
			require.NotContains(t, string(data), "hidden")
		}
		token = page.Metadata.Continue
		if token == "" {
			require.Len(t, page.Items, 5)
			break
		}
	}
	require.Equal(t, 100, calls)
}
func TestResourcePageExpiryAndNonAdvancingCursor(t *testing.T) {
	_, err := readResourcePage(func(string) (runtime.Object, error) { return nil, apierrors.NewResourceExpired("expired") }, "stale", "pods", pageFilter{})
	require.Equal(t, 410, resourceErrorCode(err))
	_, err = readResourcePage(func(string) (runtime.Object, error) {
		return &corev1.PodList{ListMeta: metav1.ListMeta{Continue: "same"}}, nil
	}, "same", "pods", pageFilter{})
	require.Error(t, err)
}

func TestFavoriteUIDs(t *testing.T) {
	got, err := favoriteUIDs("page", nil)
	require.NoError(t, err)
	require.Nil(t, got)
	for _, params := range [][]string{
		{""}, {",api"}, {"uid,uid"}, {"ab cd"}, {"a", "b"}, {"a/b"}, {"_abc"}, {strings.Repeat("x", 65)},
	} {
		_, err := favoriteUIDs("page", params)
		require.Error(t, err, "%v", params)
	}
	for _, view := range []string{"", "names", "unknown"} {
		_, err := favoriteUIDs(view, []string{"api-uid"})
		require.Error(t, err)
	}
	ids := []string{}
	for i := range 25 {
		ids = append(ids, "uid-"+strconv.Itoa(i))
	}
	got, err = favoriteUIDs("page", []string{strings.Join(ids, ",")})
	require.NoError(t, err)
	require.Len(t, got, 25)
	_, err = favoriteUIDs("page", []string{strings.Join(ids, ",") + ",another"})
	require.Error(t, err)
}

func TestResourcePageFavoritesEnforceScopeAndIdentity(t *testing.T) {
	ids, err := favoriteUIDs("page", []string{"allowed,denied,old,other"})
	require.NoError(t, err)
	filter := pageFilter{needle: "api", uids: ids, allow: func(ns string) bool { return ns == "dev" }}
	left := int64(99)
	load := func(token string) (runtime.Object, error) {
		list := &corev1.PodList{ListMeta: metav1.ListMeta{RemainingItemCount: &left}}
		if token == "" {
			list.Continue = "next"
			list.Items = []corev1.Pod{
				{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "dev", UID: "replacement"}},
				{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "prod", UID: "denied"}},
				{ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: "dev", UID: "other"}},
			}
		} else {
			require.Equal(t, "next", token)
			list.Items = []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "api-2", Namespace: "dev", UID: "allowed"}}}
		}
		return list, nil
	}
	res, err := readResourcePage(load, "", "pods", filter)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	require.Equal(t, "allowed", string(res.Items[0].(*corev1.Pod).UID))
	require.Len(t, res.Budgets, 1)
	require.Contains(t, res.Budgets, "dev/api-2")
	require.Nil(t, res.Metadata.RemainingItemCount)
	res, err = readResourcePage(load, "", "pods", pageFilter{uids: map[string]bool{"old": true}})
	require.NoError(t, err)
	require.Empty(t, res.Items)
	require.Nil(t, res.Metadata.RemainingItemCount)
	require.Nil(t, res.Budgets)

	res, err = readResourcePage(func(string) (runtime.Object, error) {
		return &corev1.NamespaceList{Items: []corev1.Namespace{
			{ObjectMeta: metav1.ObjectMeta{Name: "prod", UID: "denied"}},
		}}, nil
	}, "", "namespaces", pageFilter{uids: ids, allow: filter.allow})
	require.NoError(t, err)
	require.Empty(t, res.Items)
}
