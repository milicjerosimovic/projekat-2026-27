package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"users-service/internal/model"
	"users-service/internal/resilience"
)

type Outbox interface {
	SaveOutbox(ctx context.Context, n *model.Notification) error
}

type Config struct {
	URL       string
	Token     string
	Timeout   time.Duration
	Retention time.Duration
}

type Client struct {
	cfg     Config
	http    *http.Client
	breaker *resilience.Breaker
	outbox  Outbox
	log     *slog.Logger
}

func New(cfg Config, httpClient *http.Client, breaker *resilience.Breaker, outbox Outbox, logger *slog.Logger) *Client {
	return &Client{cfg: cfg, http: httpClient, breaker: breaker, outbox: outbox, log: logger}
}

func (c *Client) Enabled() bool {
	return c != nil && c.cfg.URL != ""
}

func (c *Client) CircuitState() string {
	if !c.Enabled() {
		return "disabled"
	}
	return c.breaker.State().String()
}

func (c *Client) Send(n model.Notification) {
	if !c.Enabled() {
		return
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	}
	go c.deliver(n)
}

func (c *Client) deliver(n model.Notification) {
	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.Timeout)
	defer cancel()

	err := c.breaker.Execute(func() error { return c.post(ctx, &n) })
	if err == nil {
		return
	}

	reason := err.Error()
	if errors.Is(err, resilience.ErrOpen) {
		reason = "circuit_open"
	}
	c.fallback(&n, reason)
}

func (c *Client) post(ctx context.Context, n *model.Notification) error {
	body, err := json.Marshal(n)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.Token != "" {
		req.Header.Set("X-Service-Token", c.cfg.Token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))

	if resp.StatusCode >= 500 {
		return fmt.Errorf("notifications servis je vratio status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		c.log.Warn("notifications servis je odbio notifikaciju", "status", resp.StatusCode, "type", n.Type)
	}
	return nil
}

func (c *Client) fallback(n *model.Notification, reason string) {
	c.log.Warn("notifikacija nije isporucena, upisujem je u outbox", "type", n.Type, "reason", reason)
	if c.outbox == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	n.Reason = reason
	n.ExpiresAt = time.Now().UTC().Add(c.cfg.Retention)
	if err := c.outbox.SaveOutbox(ctx, n); err != nil {
		c.log.Error("upis u outbox nije uspeo", "error", err.Error())
	}
}
