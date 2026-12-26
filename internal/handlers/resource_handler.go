package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ResourceHandler generic handler
type ResourceHandler[T runtime.Object] struct {
	service        service.ResourceService[T]
	clusterManager *k8s.ClusterManager
	resourceType   string
}

// NewResourceHandler creates generic handler
func NewResourceHandler[T runtime.Object](svc service.ResourceService[T], k8sManager *k8s.ClusterManager, resourceType string) *ResourceHandler[T] {
	return &ResourceHandler[T]{
		service:        svc,
		clusterManager: k8sManager,
		resourceType:   resourceType,
	}
}

// Preserve actionable API status codes instead of presenting every failure as a server error.
func resourceErrorCode(err error) int {
	var status apierrors.APIStatus
	if errors.As(err, &status) {
		if code := int(status.Status().Code); code >= 400 && code < 600 {
			return code
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return http.StatusInternalServerError
}

// filterResourceList also covers the cluster-wide collection endpoints used by search.
// Do not mutate a possibly shared list or expose the unfiltered remaining item count.
func filterResourceList(items runtime.Object, namespaces bool, allows func(string) bool) (runtime.Object, error) {
	rows, err := meta.ExtractList(items)
	if err != nil {
		return nil, err
	}
	visible := rows[:0]
	for _, row := range rows {
		obj, err := meta.Accessor(row)
		if err != nil {
			return nil, err
		}
		ns := obj.GetNamespace()
		if namespaces {
			ns = obj.GetName()
		}
		if (ns == "" && !namespaces) || (ns != "" && allows(ns)) {
			visible = append(visible, row)
		}
	}
	filtered := items.DeepCopyObject()
	if err := meta.SetList(filtered, visible); err != nil {
		return nil, err
	}
	list, err := meta.ListAccessor(filtered)
	if err != nil {
		return nil, err
	}
	list.SetRemainingItemCount(nil)
	return filtered, nil
}

// List handles list requests
func (h *ResourceHandler[T]) List(c *gin.Context) {
	if !validateResourceList(c) {
		return
	}
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return // Error already handled in GetClientFromQuery
	}

	namespace := c.Param("namespace")
	id := k8s.RequestClusterID(c, h.clusterManager)
	var allow func(string) bool
	if namespace == "" && !k8s.AllowClusterAccess(c, id, "*") {
		allow = func(ns string) bool { return k8s.AllowClusterAccess(c, id, ns) }
	}
	selector := c.Query("labelSelector")
	limit, err := strconv.ParseInt(c.DefaultQuery("limit", "0"), 10, 64)
	if err != nil || limit < 0 {
		utils.ApiError(c, http.StatusBadRequest, "invalid limit")
		return
	}
	load := func(token string) (runtime.Object, error) {
		return h.service.List(c.Request.Context(), k8sClient.Clientset, namespace, selector, limit, token)
	}
	token, protect, ok := scopedCursor(c, id, h.resourceType)
	if !ok {
		return
	}
	view := c.Query("view")
	ids, err := favoriteUIDs(view, c.QueryArray("matchUID"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if view == "names" || view == "page" {
		if limit < 1 || limit > 500 {
			utils.ApiError(c, http.StatusBadRequest, "page limit must be between 1 and 500")
			return
		}
		needle := strings.ToLower(strings.TrimSpace(c.Query("nameContains")))
		page, err := readResourcePage(load, token, h.resourceType, pageFilter{
			needle: needle, namesOnly: view == "names", allow: allow, uids: ids,
		})
		if err != nil {
			utils.ApiError(c, resourceErrorCode(err), "failed to get resource page")
			return
		}
		next, ok := protect(page.Metadata.Continue)
		if !ok {
			return
		}
		page.Metadata.Continue = next
		utils.ApiSuccess(c, page, "")
		return
	}

	items, err := load(token)
	if err == nil && allow != nil {
		items, err = filterResourceList(items, h.resourceType == "namespaces", allow)
	}
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to get resource list")
		return
	}
	if info, err := meta.ListAccessor(items); err != nil {
		utils.ApiError(c, 503, "invalid resource collection")
		return
	} else {
		next, ok := protect(info.GetContinue())
		if !ok {
			return
		}
		if next != "" {
			// Do not change metadata on a shared cache object.
			items = items.DeepCopyObject()
			clone, _ := meta.ListAccessor(items)
			clone.SetContinue(next)
		}
	}
	utils.ApiSuccess(c, items, "successfully retrieved resource list")
}

// Get handles single resource retrieval requests
func (h *ResourceHandler[T]) Get(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	namespace := c.Param("namespace")
	name := c.Param("name")

	if h.resourceType == "namespaces" {
		name = namespace
	}
	item, err := h.service.Get(k8sClient.Clientset, namespace, name)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to get resource", err.Error())
		return
	}
	if !confirmResourceScope(c, k8s.RequestClusterID(c, h.clusterManager)) {
		return
	}
	c.Header("Cache-Control", "no-store")
	auditObject(c, item)
	item.GetObjectKind().SetGroupVersionKind(resourceKind(item))
	utils.ApiSuccess(c, item, "successfully retrieved resource")
}

// Create handles resource creation requests
func (h *ResourceHandler[T]) Create(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	namespace := c.Param("namespace")

	var obj T
	// Kubernetes Create API requires a complete object, so we bind from request body
	if err := c.ShouldBindJSON(&obj); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid request body format", err.Error())
		return
	}

	created, err := h.service.Create(k8sClient.Clientset, namespace, obj)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to create resource", err.Error())
		return
	}
	auditObject(c, created)
	utils.ApiSuccess(c, created, "resource created successfully")
}

func validateUpdateTarget(obj runtime.Object, namespace, name string) error {
	if obj == nil || reflect.ValueOf(obj).IsNil() {
		return fmt.Errorf("resource is required")
	}
	m, err := meta.Accessor(obj)
	if err != nil {
		return err
	}
	if name == "" || m.GetName() != name || m.GetNamespace() != namespace {
		return fmt.Errorf("metadata.name and metadata.namespace must match the request path")
	}
	if m.GetUID() == "" || m.GetResourceVersion() == "" {
		return fmt.Errorf("metadata.uid and metadata.resourceVersion are required for updates")
	}
	return nil
}

// Update handles resource update requests
func (h *ResourceHandler[T]) Update(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	namespace := c.Param("namespace")
	name := c.Param("name")

	var obj T
	if err := c.ShouldBindJSON(&obj); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid request body format", err.Error())
		return
	}

	targetNS, targetName := namespace, name
	if h.resourceType == "namespaces" {
		targetNS, targetName = "", namespace
	}
	if err := validateUpdateTarget(obj, targetNS, targetName); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	auditObject(c, obj)
	if dep, ok := any(obj).(*appsv1.Deployment); ok && protectDeployment(c, h.clusterManager, k8sClient.Clientset, nil, dep, nil, false) {
		return
	}
	updated, err := h.service.Update(k8sClient.Clientset, namespace, name, obj)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to update resource", err.Error())
		return
	}
	auditObject(c, updated)
	utils.ApiSuccess(c, updated, "resource updated successfully")
}

// Patch handles resource patch requests (for partial updates like scaling)
func (h *ResourceHandler[T]) Patch(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	namespace := c.Param("namespace")
	name := c.Param("name")

	// For PATCH requests, we expect a partial update object
	var patchData map[string]interface{}
	if err := c.ShouldBindJSON(&patchData); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid patch data format", err.Error())
		return
	}

	// Get the current resource first
	current, err := h.service.Get(k8sClient.Clientset, namespace, name)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to get current resource", err.Error())
		return
	}

	auditObject(c, current)
	// Apply patch to the current resource
	// This is a simplified patch implementation - in production you might want to use strategic merge patch
	updated, err := h.service.Patch(k8sClient.Clientset, namespace, name, current, patchData)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to patch resource", err.Error())
		return
	}
	utils.ApiSuccess(c, updated, "resource patched successfully")
}

// Delete handles resource deletion requests
func (h *ResourceHandler[T]) Delete(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	namespace := c.Param("namespace")
	name := c.Param("name")

	err := h.service.Delete(c.Request.Context(), k8sClient.Clientset, namespace, name, metav1.DeleteOptions{})
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to delete resource", err.Error())
		return
	}
	utils.ApiSuccess(c, nil, "resource deleted successfully")
}

// Watch handles resource watch requests via Server-Sent Events
func (h *ResourceHandler[T]) Watch(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}

	namespace := c.Param("namespace")
	name := c.Param("name")
	cluster := k8s.RequestClusterID(c, h.clusterManager)
	selector := c.Query("labelSelector")
	resourceVersion := c.Query("resourceVersion")
	timeoutSeconds, _ := strconv.ParseInt(c.DefaultQuery("timeoutSeconds", "0"), 10, 64)

	watcher, err := h.service.Watch(c.Request.Context(), k8sClient.Clientset, namespace, name, selector, resourceVersion, timeoutSeconds)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "failed to watch resource", err.Error())
		return
	}
	defer watcher.Stop()
	if !confirmResourceScope(c, cluster) {
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-store")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Flush()

	reauthorize := time.NewTicker(5 * time.Second)
	defer reauthorize.Stop()
	clientGone := c.Request.Context().Done()
	for {
		select {
		case <-clientGone:
			return
		case <-reauthorize.C:
			if !resourceReadAllowed(c, cluster) {
				return
			}
		case event, ok := <-watcher.ResultChan():
			if !ok {
				return
			}

			obj, err := meta.Accessor(event.Object)
			if err != nil || !resourceReadAllowed(c, cluster) {
				return
			}
			if obj.GetName() != name || obj.GetNamespace() != namespace {
				continue
			}
			payload := gin.H{
				"type":   string(event.Type),
				"object": event.Object,
			}
			data, err := json.Marshal(payload)
			if err != nil {
				fmt.Fprintf(c.Writer, "event: error\ndata: %q\n\n", err.Error())
				c.Writer.Flush()
				return
			}

			fmt.Fprintf(c.Writer, "event: watch\ndata: %s\n\n", data)
			c.Writer.Flush()
		}
	}
}
