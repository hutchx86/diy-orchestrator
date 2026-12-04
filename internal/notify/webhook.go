// Package notify delivers alert events to an operator-controlled webhook.
package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/alerts"
)

const queueSize = 64

// Webhook posts alert lifecycle events as JSON. It drops events when the local
// queue is full rather than blocking alert reconciliation.
type Webhook struct {
	url    string
	client *http.Client
	logger *log.Logger
	queue  chan alerts.Event
	done   chan struct{}
	wg     sync.WaitGroup
}

// NewWebhook validates the endpoint and starts the delivery worker.
func NewWebhook(endpoint string, client *http.Client, logger *log.Logger) (*Webhook, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("notify: webhook must be an http or https URL")
	}
	if u.User != nil {
		return nil, fmt.Errorf("notify: webhook must not contain credentials")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	if logger == nil {
		logger = log.Default()
	}
	w := &Webhook{
		url: endpoint, client: client, logger: logger,
		queue: make(chan alerts.Event, queueSize),
		done:  make(chan struct{}),
	}
	w.wg.Add(1)
	go w.run()
	return w, nil
}

// Notify queues one event. It never blocks the caller.
func (w *Webhook) Notify(ev alerts.Event) {
	if w == nil {
		return
	}
	select {
	case w.queue <- ev:
	default:
		w.logger.Printf("notify: webhook queue full, dropping %s alert %s", ev.Status, ev.Alert.ID)
	}
}

// Close stops the worker after the current request finishes.
func (w *Webhook) Close() {
	if w == nil {
		return
	}
	close(w.done)
	w.wg.Wait()
}

func (w *Webhook) run() {
	defer w.wg.Done()
	for {
		select {
		case ev := <-w.queue:
			w.post(ev)
		case <-w.done:
			return
		}
	}
}

func (w *Webhook) post(ev alerts.Event) {
	payload := struct {
		Schema string       `json:"schema"`
		Status string       `json:"status"`
		At     time.Time    `json:"at"`
		Alert  alerts.Alert `json:"alert"`
	}{
		Schema: "diy.orchestrator.alert/v1",
		Status: ev.Status,
		At:     ev.At,
		Alert:  ev.Alert,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		w.logger.Printf("notify: encode webhook: %v", err)
		return
	}
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequest(http.MethodPost, w.url, bytes.NewReader(body))
		if err != nil {
			w.logger.Printf("notify: request: %v", err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "diy-orchestrator/alert-webhook")
		resp, err := w.client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return
			}
			w.logger.Printf("notify: webhook HTTP %d", resp.StatusCode)
		} else {
			w.logger.Printf("notify: webhook: %v", err)
		}
		select {
		case <-time.After(time.Duration(attempt+1) * time.Second):
		case <-w.done:
			return
		}
	}
}
