package handlers

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

// PodLogsHandler struct
type PodLogsHandler struct {
	service        *service.PodLogsService
	clusterManager *k8s.ClusterManager
	upgrader       websocket.Upgrader
}

// NewPodLogsHandler creates a new PodLogsHandler
func NewPodLogsHandler(service *service.PodLogsService, clusterManager *k8s.ClusterManager) *PodLogsHandler {
	return &PodLogsHandler{
		service:        service,
		clusterManager: clusterManager,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				return true
			},
		},
	}
}

// GetPodLogs handles WebSocket requests for pod logs
func (h *PodLogsHandler) GetPodLogs(c *gin.Context) {
	k8sClient, ok := k8s.GetClientFromQuery(c, h.clusterManager)
	if !ok {
		return
	}
	cluster := k8s.RequestClusterID(c, h.clusterManager)
	if len(c.QueryArray("clusterId")) > 1 || len(c.QueryArray("uid")) > 1 || len(c.QueryArray("container")) > 1 {
		utils.ApiError(c, http.StatusBadRequest, "ambiguous log target")
		return
	}
	ws, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer ws.Close()
	closeCode := websocket.ClosePolicyViolation
	defer func() {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(closeCode, ""), time.Now().Add(time.Second))
	}()
	namespace := strings.TrimSpace(c.Param("namespace"))
	name := strings.TrimSpace(c.Param("name"))
	container := c.Query("container")
	timestamps := c.Query("timestamps") == "true"
	tailLinesStr := c.Query("tailLines")

	if !utils.ValidateNamespace(namespace) || len(validation.IsDNS1123Subdomain(name)) > 0 {
		ws.WriteMessage(websocket.TextMessage, []byte("Invalid namespace or pod name"))
		return
	}
	if container == "" {
		ws.WriteMessage(websocket.TextMessage, []byte("Container name is required"))
		return
	}

	pod, err := h.service.Get(k8sClient.Clientset, namespace, name)
	if err != nil {
		if errors.IsNotFound(err) {
			ws.WriteMessage(websocket.TextMessage, []byte("Pod not found"))
			return
		}
		ws.WriteMessage(websocket.TextMessage, []byte("Failed to get pod info"))
		return
	}

	containerFound := false
	for _, cont := range append(pod.Spec.Containers, pod.Spec.InitContainers...) {
		if cont.Name == container {
			containerFound = true
			break
		}
	}
	if !containerFound {
		ws.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("Container '%s' not found in pod '%s'", container, name)))
		return
	}

	if uid := c.Query("uid"); uid != "" && uid != string(pod.UID) {
		ws.WriteMessage(websocket.TextMessage, []byte("Pod identity changed. Refresh the workload."))
		return
	}
	logOptions, err := buildLogOptions(container, timestamps, tailLinesStr, c.Query("follow") == "true", c.Query("previous") == "true", c.Query("sinceSeconds"))
	if err != nil {
		ws.WriteMessage(websocket.TextMessage, []byte(err.Error()))
		return
	}
	ws.SetReadLimit(1024)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	go func() {
		for {
			_, _, err := ws.ReadMessage()
			if err != nil {
				cancel()
				break
			}
		}
	}()

	// The scanner may be blocked waiting for a line. Cancel the upstream
	// request on expiry, logout, a revoked grant or a role policy change.
	read := c.Copy()
	read.Request = c.Request.WithContext(ctx)
	go monitorLogAccess(ctx, 5*time.Second, func() bool { return resourceReadAllowed(read, cluster) }, cancel)
	logStream, err := h.service.GetPodLogs(ctx, k8sClient.Clientset, namespace, name, logOptions)
	if err != nil {
		if ctx.Err() == nil {
			ws.WriteMessage(websocket.TextMessage, []byte("Failed to get log stream"))
		}
		return
	}
	defer logStream.Close()
	if !resourceReadAllowed(c, cluster) {
		return
	}
	scanner := bufio.NewScanner(logStream)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
			ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err := ws.WriteMessage(websocket.TextMessage, scanner.Bytes())
			if err != nil {
				return
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	closeCode = websocket.CloseNormalClosure
	if scanner.Err() != nil {
		closeCode = websocket.CloseInternalServerErr
		ws.WriteMessage(websocket.TextMessage, []byte("Log stream interrupted"))
	}
}

func monitorLogAccess(ctx context.Context, interval time.Duration, allowed func() bool, cancel context.CancelFunc) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !allowed() {
				cancel()
				return
			}
		}
	}
}

func buildLogOptions(container string, timestamps bool, tail string, follow, previous bool, since string) (*corev1.PodLogOptions, error) {
	lines := int64(1000)
	if tail != "" {
		n, err := strconv.ParseInt(tail, 10, 64)
		if err != nil || n < 1 || n > 10000 {
			return nil, fmt.Errorf("tailLines must be 1–10000")
		}
		lines = n
	}
	opts := &corev1.PodLogOptions{Container: container, Timestamps: timestamps, Follow: follow && !previous, Previous: previous, TailLines: &lines}
	if since != "" {
		seconds, err := strconv.ParseInt(since, 10, 64)
		if err != nil || seconds < 1 || seconds > 604800 {
			return nil, fmt.Errorf("sinceSeconds must be 1–604800")
		}
		opts.SinceSeconds = &seconds
	}
	return opts, nil
}
