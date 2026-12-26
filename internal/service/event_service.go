package service

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// EventService is bound to a single authorized cluster for the lifetime of a request.
type EventService struct {
	client  kubernetes.Interface
	allowed func(string) bool
}

func NewEventService(client kubernetes.Interface, allowed func(string) bool) *EventService {
	return &EventService{client: client, allowed: allowed}
}

// Read one page at a time. Keep only the newest requested rows while
// counting all matches inside the caller's namespace permissions.
func (s *EventService) list(ctx context.Context, req models.EventListRequest, match func(*corev1.Event) bool) (*models.EventListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	opts := metav1.ListOptions{Limit: 500}
	if req.Type == corev1.EventTypeWarning {
		opts.FieldSelector = "type=Warning"
	}
	since, parseErr := time.Parse(time.RFC3339, req.Since)
	result := &models.EventListResponse{Events: []models.ClusterEvent{}}
	for {
		page, err := s.client.CoreV1().Events(req.Namespace).List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to list events: %w", err)
		}
		for i := range page.Items {
			event := &page.Items[i]
			if !s.allowed(event.Namespace) || (match != nil && !match(event)) {
				continue
			}
			row := models.ConvertK8sEventToClusterEvent(event)
			if (req.Type != "" && row.Type != req.Type) || (parseErr == nil && row.LastTime.Before(since)) {
				continue
			}
			result.Total++
			result.Events = append(result.Events, row)
		}
		if req.Limit > 0 || page.Continue == "" {
			sort.SliceStable(result.Events, func(i, j int) bool {
				return result.Events[i].LastTime.After(result.Events[j].LastTime)
			})
			if req.Limit > 0 && len(result.Events) > req.Limit {
				clear(result.Events[req.Limit:])
				result.Events = result.Events[:req.Limit]
			}
		}
		if page.Continue == "" {
			return result, nil
		}
		opts.Continue = page.Continue
	}
}

func (s *EventService) ListEvents(ctx context.Context, req models.EventListRequest) (*models.EventListResponse, error) {
	if req.Limit <= 0 {
		req.Limit = 50
	}
	req.Limit = min(req.Limit, 200)
	return s.list(ctx, req, nil)
}

// GetRecentEvents retrieves the most recent cluster events (for dashboard)
func (s *EventService) GetRecentEvents(ctx context.Context, namespace string, limit int) ([]models.ClusterEvent, error) {
	if limit <= 0 {
		limit = 10
	}

	req := models.EventListRequest{
		Limit: limit, Namespace: namespace,
	}

	response, err := s.ListEvents(ctx, req)
	if err != nil {
		return nil, err
	}

	return response.Events, nil
}

// GetEventsByObject retrieves events related to a specific Kubernetes object.
func (s *EventService) GetEventsByObject(ctx context.Context, namespace, kind, name string) ([]models.ClusterEvent, error) {
	result, err := s.list(ctx, models.EventListRequest{Namespace: namespace}, func(event *corev1.Event) bool {
		obj := event.InvolvedObject
		return obj.Kind == kind && obj.Name == name && (namespace == "" || obj.Namespace == namespace)
	})
	if err != nil {
		return nil, err
	}
	return result.Events, nil
}
