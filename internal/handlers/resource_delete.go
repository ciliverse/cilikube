package handlers

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Resource versions are opaque. Preserve the exact string from the reviewed
// object, including leading zeroes, rather than parsing it as an integer.
var deleteVersion = regexp.MustCompile(`^[!-~]{1,256}$`)

func deleteTarget(raw string) (string, *metav1.Preconditions) {
	q, err := url.ParseQuery(raw)
	if err != nil || len(q) != 3 || len(q["clusterId"]) != 1 || len(q["uid"]) != 1 || len(q["resourceVersion"]) != 1 {
		return "", nil
	}
	id, uid, rv := q.Get("clusterId"), types.UID(q.Get("uid")), q.Get("resourceVersion")
	if id == "" || id != strings.TrimSpace(id) || !resourceUID.MatchString(string(uid)) || !deleteVersion.MatchString(rv) {
		return "", nil
	}
	return id, &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}
}

// DeleteIfCurrent has a dedicated route so old servers cannot silently ignore
// the preconditions and perform a name-only delete. Never retry on conflict.
func (h *ResourceHandler[T]) DeleteIfCurrent(c *gin.Context) {
	id, pre := deleteTarget(c.Request.URL.RawQuery)
	ns, name := c.Param("namespace"), c.Param("name")
	if pre == nil || name == "" || h.resourceType == "namespaces" {
		utils.ApiError(c, http.StatusBadRequest, "expected one clusterId, uid and resourceVersion")
		return
	}
	if ns == "" && !k8s.AllowClusterAccess(c, id, "*") {
		auth.SetAuditTarget(c, id, "")
		utils.ApiError(c, http.StatusForbidden, "cluster-wide access required")
		return
	}
	client, ok := k8s.GetClientFor(c, h.clusterManager, id, ns)
	if !ok {
		return
	}
	auth.SetAuditObject(c, string(*pre.UID), name)
	err := h.service.Delete(c.Request.Context(), client.Clientset, ns, name, metav1.DeleteOptions{Preconditions: pre})
	if err != nil {
		code := resourceErrorCode(err)
		if code == http.StatusConflict {
			utils.ApiError(c, code, "resource changed, review the current object before deleting")
			return
		}
		utils.ApiError(c, code, "failed to delete resource", err.Error())
		return
	}
	utils.ApiSuccess(c, nil, "resource deletion accepted")
}
