package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"users-service/internal/model"
	"users-service/internal/resilience"
)

type fakeOutbox struct {
	mu    sync.Mutex
	items []model.Notification
}

func (f *fakeOutbox) SaveOutbox(ctx context.Context, n *model.Notification) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, *n)
	return nil
}

func (f *fakeOutbox) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.items)
}

func newTestClient(url string, outbox Outbox) *Client {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	httpClient := &http.Client{Timeout: time.Second}
	breaker := resilience.NewBreaker("test", 2, time.Hour, nil)
	return New(Config{URL: url, Timeout: time.Second, Retention: time.Hour}, httpClient, breaker, outbox, logger)
}

func sample() model.Notification {
	return model.Notification{UserID: "u1", Type: "test", Title: "t", Message: "m"}
}

func TestDeliverSuccessDoesNotUseOutbox(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	outbox := &fakeOutbox{}
	c := newTestClient(srv.URL, outbox)
	c.deliver(sample())

	if atomic.LoadInt32(&hits) != 1 || outbox.count() != 0 {
		t.Fatalf("hits=%d outbox=%d", hits, outbox.count())
	}
}

func TestServerErrorsFallBackToOutboxAndOpenBreaker(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	outbox := &fakeOutbox{}
	c := newTestClient(srv.URL, outbox)
	c.deliver(sample())
	c.deliver(sample())
	c.deliver(sample())

	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("treci poziv ne sme da stigne do servera, pogodaka: %d", hits)
	}
	if outbox.count() != 3 {
		t.Fatalf("sve tri notifikacije moraju da zavrse u outbox-u, a ima ih %d", outbox.count())
	}
	if c.CircuitState() != "open" {
		t.Fatalf("breaker je trebalo da bude otvoren, stanje: %s", c.CircuitState())
	}
	if outbox.items[2].Reason != "circuit_open" {
		t.Fatalf("ocekivan razlog circuit_open, dobijeno %q", outbox.items[2].Reason)
	}
}

func TestClientErrorIsNotCountedAsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	outbox := &fakeOutbox{}
	c := newTestClient(srv.URL, outbox)
	for i := 0; i < 5; i++ {
		c.deliver(sample())
	}
	if outbox.count() != 0 || c.CircuitState() != "closed" {
		t.Fatalf("4xx ne sme da otvori breaker: outbox=%d stanje=%s", outbox.count(), c.CircuitState())
	}
}

func TestUnreachableServerFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	outbox := &fakeOutbox{}
	c := newTestClient(url, outbox)
	c.deliver(sample())
	if outbox.count() != 1 {
		t.Fatalf("nedostupan servis mora da zavrsi u outbox-u, a ima ih %d", outbox.count())
	}
}

func TestDisabledClientDoesNothing(t *testing.T) {
	var c *Client
	c.Send(sample())
	if c.Enabled() || c.CircuitState() != "disabled" {
		t.Fatal("nil klijent mora biti iskljucen")
	}
}
