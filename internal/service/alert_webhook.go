package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"gorm.io/gorm"
)

func (m *MonitoringService) configureWebhook(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("CILIKUBE_ALERT_WEBHOOK_URL requires an HTTPS receiver URL without user credentials or fragment")
	}
	m.webhookURL = raw
	m.webhookClient = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return nil
}

// A receiver gets the latest state per alert. A recovery supersedes any
// pending firing delivery. A short lease permits recovery after a crash.
func (m *MonitoringService) deliverWebhooks(ctx context.Context, now time.Time) error {
	if m.webhookURL == "" || m.db == nil {
		return nil
	}
	due := func(db *gorm.DB) *gorm.DB {
		return db.Where("webhook_status = ? AND next_attempt <= ? AND (silenced_until IS NULL OR silenced_until <= ?)", "pending", now, now)
	}
	var batch []Alert
	if err := due(m.db.WithContext(ctx)).Order("next_attempt ASC").Limit(20).Find(&batch).Error; err != nil {
		return err
	}
	for _, a := range batch {
		job := func() *gorm.DB {
			return m.db.WithContext(ctx).Model(&Alert{}).Where("id = ? AND delivery_id = ?", a.ID, a.DeliveryID)
		}
		lease := due(job()).Update("next_attempt", time.Now().UTC().Add(30*time.Second))
		if lease.Error != nil {
			return lease.Error
		}
		if lease.RowsAffected == 0 {
			continue
		}
		payload, err := json.Marshal(map[string]any{"id": a.ID, "deliveryId": a.DeliveryID, "clusterId": a.ClusterID, "fingerprint": a.Fingerprint, "source": a.Source, "level": a.Level, "title": a.Title, "description": a.Description, "resolved": a.Resolved, "timestamp": a.Timestamp})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.webhookURL, bytes.NewReader(payload))
		if err != nil {
			return errors.New("invalid webhook request")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", a.DeliveryID)
		resp, err := m.webhookClient.Do(req)
		sent := err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300
		if resp != nil {
			resp.Body.Close()
		}
		attempts := a.Attempts + 1
		status := "sent"
		var next *time.Time
		if !sent {
			status = "failed"
			if attempts < 5 {
				status = "pending"
				retry := time.Now().UTC().Add((30 * time.Second) << (attempts - 1))
				next = &retry
			}
		}
		if err := job().Updates(map[string]any{"attempts": attempts, "webhook_status": status, "next_attempt": next}).Error; err != nil {
			return err
		}
	}
	return nil
}
