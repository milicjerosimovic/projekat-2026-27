package resilience

import (
	"errors"
	"testing"
	"time"
)

var errBoom = errors.New("boom")

func newTestBreaker(threshold int, cooldown time.Duration, clock *time.Time) *Breaker {
	b := NewBreaker("test", threshold, cooldown, nil)
	b.now = func() time.Time { return *clock }
	return b
}

func TestBreakerOpensAfterThresholdFailures(t *testing.T) {
	clock := time.Unix(1000, 0)
	b := newTestBreaker(3, time.Minute, &clock)

	for i := 0; i < 3; i++ {
		if err := b.Execute(func() error { return errBoom }); !errors.Is(err, errBoom) {
			t.Fatalf("ocekivana originalna greska, dobijeno %v", err)
		}
	}
	if b.State() != Open {
		t.Fatalf("breaker je trebalo da bude otvoren, stanje: %s", b.State())
	}

	called := false
	err := b.Execute(func() error { called = true; return nil })
	if !errors.Is(err, ErrOpen) || called {
		t.Fatal("otvoren breaker ne sme da poziva funkciju")
	}
}

func TestBreakerSuccessResetsFailureCount(t *testing.T) {
	clock := time.Unix(1000, 0)
	b := newTestBreaker(2, time.Minute, &clock)

	_ = b.Execute(func() error { return errBoom })
	_ = b.Execute(func() error { return nil })
	_ = b.Execute(func() error { return errBoom })
	if b.State() != Closed {
		t.Fatal("uspeh izmedju gresaka mora da vrati brojac na nulu")
	}
}

func TestBreakerHalfOpenRecovers(t *testing.T) {
	clock := time.Unix(1000, 0)
	b := newTestBreaker(1, time.Minute, &clock)

	_ = b.Execute(func() error { return errBoom })
	if b.State() != Open {
		t.Fatal("ocekivano stanje open")
	}

	clock = clock.Add(2 * time.Minute)
	if b.State() != HalfOpen {
		t.Fatalf("posle cooldown-a ocekivano half-open, dobijeno %s", b.State())
	}
	if err := b.Execute(func() error { return nil }); err != nil {
		t.Fatalf("probni poziv je trebalo da prodje: %v", err)
	}
	if b.State() != Closed {
		t.Fatal("uspesan probni poziv mora da zatvori breaker")
	}
}

func TestBreakerHalfOpenFailureReopens(t *testing.T) {
	clock := time.Unix(1000, 0)
	b := newTestBreaker(1, time.Minute, &clock)

	_ = b.Execute(func() error { return errBoom })
	clock = clock.Add(2 * time.Minute)
	_ = b.Execute(func() error { return errBoom })
	if b.State() != Open {
		t.Fatal("neuspesan probni poziv mora ponovo da otvori breaker")
	}
}

func TestBreakerReportsStateChanges(t *testing.T) {
	clock := time.Unix(1000, 0)
	var changes []string
	b := NewBreaker("smtp", 1, time.Minute, func(name string, from, to State) {
		changes = append(changes, name+":"+from.String()+"->"+to.String())
	})
	b.now = func() time.Time { return clock }

	_ = b.Execute(func() error { return errBoom })
	if len(changes) != 1 || changes[0] != "smtp:closed->open" {
		t.Fatalf("neocekivane promene stanja: %v", changes)
	}
}
