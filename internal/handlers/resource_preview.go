package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	gateway "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned/scheme"
)

// Typed client-go decoders routinely clear TypeMeta. Restore it from the
// registered Go type rather than trusting a version supplied by the editor.
func resourceKind(obj runtime.Object) schema.GroupVersionKind {
	kinds, _, err := scheme.Scheme.ObjectKinds(obj)
	if err != nil {
		kinds, _, _ = gateway.Scheme.ObjectKinds(obj)
	}
	if len(kinds) > 0 {
		return kinds[0]
	}
	return schema.GroupVersionKind{}
}

// Never return a raw admission response. Webhooks can include submitted data in errors.
func rejectChange(c *gin.Context, err error) {
	reason := string(apierrors.ReasonForError(err))
	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Details != nil {
		// Only include field names, never the rejected value or webhook message.
		for _, cause := range status.Status().Details.Causes {
			if cause.Field != "" && len(cause.Field) < 150 {
				reason += " · " + cause.Field
				break
			}
		}
	}
	utils.ApiError(c, resourceErrorCode(err), "Kubernetes rejected the change", reason)
}

func (h *ResourceHandler[T]) Preview(c *gin.Context) {
	if strings.TrimSpace(c.Query("clusterId")) == "" || k8s.IsShowcase() {
		utils.ApiError(c, 400, "preview requires an explicit, writable cluster")
		return
	}
	client, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	var obj T
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&obj); err != nil || reflect.ValueOf(obj).IsNil() {
		utils.ApiError(c, 400, "invalid resource or unknown field")
		return
	}
	ns, name := c.Param("namespace"), c.Param("name")
	if h.resourceType == "namespaces" {
		name, ns = ns, ""
	}
	update := c.Request.Method == http.MethodPut
	m, err := meta.Accessor(obj)
	gvk := obj.GetObjectKind().GroupVersionKind()
	expected := resourceKind(obj)
	if err != nil || m.GetNamespace() != ns || m.GetName() == "" || expected.Empty() || expected != gvk || (update && validateUpdateTarget(obj, ns, name) != nil) {
		utils.ApiError(c, 400, "verify apiVersion, kind, name, namespace and version")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	var before runtime.Object
	if update {
		live, err := h.service.GetContext(ctx, client.Clientset, ns, name)
		if err != nil {
			rejectChange(c, err)
			return
		}
		auditObject(c, live)
		current, _ := meta.Accessor(live)
		if current.GetUID() != m.GetUID() || current.GetResourceVersion() != m.GetResourceVersion() {
			utils.ApiError(c, 409, "resource changed")
			return
		}
		live.GetObjectKind().SetGroupVersionKind(expected)
		before = live
		if dep, ok := any(obj).(*appsv1.Deployment); ok && protectDeployment(c, h.clusterManager, client.Clientset, before.(*appsv1.Deployment), dep, nil, true) {
			return
		}
	}
	result, err := h.service.Preview(ctx, client.Clientset, ns, obj, update)
	if err != nil {
		rejectChange(c, err)
		return
	}
	result.GetObjectKind().SetGroupVersionKind(expected)
	preview := changePreview(before, obj, result, h.resourceType == "secrets")
	auditChanges(c, "preview", preview)
	utils.ApiSuccess(c, preview, "")
}

type fieldChange struct {
	Field  string    `json:"field"`
	Values [3]string `json:"values"`
}

type previewResult struct {
	ApprovalRequired bool          `json:"approvalRequired,omitempty"`
	DryRun           bool          `json:"dryRun"`
	Changes          []fieldChange `json:"changes"`
	Truncated        bool          `json:"truncated"`
}

// Only display known non-sensitive scalar fields. Opaque numbers indicate equality
// within one row, without revealing secrets or leaked webhook text.
func changePreview(before, draft, admitted any, secret bool) previewResult {
	out := previewResult{DryRun: true, Changes: []fieldChange{}}
	var values [3]any
	for i, v := range []any{before, draft, admitted} {
		raw, err := json.Marshal(v)
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err != nil || dec.Decode(&values[i]) != nil {
			out.Truncated = true
			return out
		}
		if m, ok := values[i].(map[string]any); ok {
			delete(m, "status")
			if md, ok := m["metadata"].(map[string]any); ok {
				for _, key := range []string{"managedFields", "creationTimestamp", "generation", "resourceVersion", "uid"} {
					delete(md, key)
				}
			}
		}
	}
	var visit func(string, [3]any, bool)
	visit = func(path string, vals [3]any, hidden bool) {
		if out.Truncated || (reflect.DeepEqual(vals[0], vals[1]) && reflect.DeepEqual(vals[1], vals[2])) {
			return
		}
		keys := map[string]bool{}
		branch := true
		var children [3]map[string]any
		for i, v := range vals {
			switch x := v.(type) {
			case map[string]any:
				children[i] = x
			case []any:
				children[i] = map[string]any{}
				for j, item := range x {
					children[i][strconv.Itoa(j)] = item
				}
			case nil:
			default:
				branch = false
			}
			for k := range children[i] {
				keys[k] = true
			}
		}
		if branch && len(keys) > 0 {
			names := make([]string, 0, len(keys))
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				field := k
				if path != "" {
					field = path + "." + k
				}
				mask := hidden
				switch k {
				case "data", "binaryData", "stringData", "annotations", "labels", "env", "envFrom", "args", "command", "secret", "httpHeaders", "volumes", "value", "parameters":
					mask = true
				}
				visit(field, [3]any{children[0][k], children[1][k], children[2][k]}, mask)
				if out.Truncated {
					break
				}
			}
			return
		}
		if len(out.Changes) >= 500 {
			out.Truncated = true
			return
		}
		row := fieldChange{Field: path}
		leaf := path[strings.LastIndex(path, ".")+1:]
		for i, v := range vals {
			if v == nil {
				row.Values[i] = "—"
				continue
			}
			show := false
			switch leaf {
			case "suspend", "schedule", "timeZone", "concurrencyPolicy", "image", "replicas", "containerPort", "port", "targetPort", "protocol", "name", "namespace", "kind", "apiVersion", "imagePullPolicy", "restartPolicy", "type", "cpu", "memory", "maxSurge", "maxUnavailable", "minReadySeconds", "terminationGracePeriodSeconds", "dnsPolicy", "schedulerName":
				switch v.(type) {
				case string, json.Number, bool:
					show = true
				}
			}
			if show && !hidden {
				row.Values[i] = fmt.Sprint(v)
				continue
			}
			pos := 0
			for pos < i && !reflect.DeepEqual(v, vals[pos]) {
				pos++
			}
			row.Values[i] = fmt.Sprintf("••• %d", pos+1)
		}
		out.Changes = append(out.Changes, row)
	}
	visit("", values, secret)
	return out
}
