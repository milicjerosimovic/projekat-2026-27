package resilience

import (
	"errors"
	"sync"
	"time"
)

type State int

const (
	Closed State = iota
	Open
	HalfOpen
)

func (s State) String() string {
	switch s {
	case Open:
		return "open"
	case HalfOpen:
		return "half-open"
	default:
		return "closed"
	}
}

var ErrOpen = errors.New("circuit breaker je otvoren")

type Breaker struct {
	mu          sync.Mutex
	name        string
	threshold   int
	cooldown    time.Duration
	state       State
	failures    int
	openedAt    time.Time
	trialActive bool
	now         func() time.Time
	onChange    func(name string, from, to State)
}

func NewBreaker(name string, threshold int, cooldown time.Duration, onChange func(name string, from, to State)) *Breaker {
	return &Breaker{
		name:      name,
		threshold: threshold,
		cooldown:  cooldown,
		now:       time.Now,
		onChange:  onChange,
	}
}

func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentLocked()
}

func (b *Breaker) Execute(fn func() error) error {
	b.mu.Lock()
	switch b.currentLocked() {
	case Open:
		b.mu.Unlock()
		return ErrOpen
	case HalfOpen:
		if b.trialActive {
			b.mu.Unlock()
			return ErrOpen
		}
		b.trialActive = true
	}
	b.mu.Unlock()

	err := fn()

	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		b.failureLocked()
		return err
	}
	b.successLocked()
	return nil
}

func (b *Breaker) currentLocked() State {
	if b.state == Open && b.now().Sub(b.openedAt) >= b.cooldown {
		b.trialActive = false
		b.setLocked(HalfOpen)
	}
	return b.state
}

func (b *Breaker) failureLocked() {
	if b.state == HalfOpen {
		b.openLocked()
		return
	}
	b.failures++
	if b.failures >= b.threshold {
		b.openLocked()
	}
}

func (b *Breaker) successLocked() {
	b.failures = 0
	b.trialActive = false
	b.setLocked(Closed)
}

func (b *Breaker) openLocked() {
	b.openedAt = b.now()
	b.trialActive = false
	b.failures = 0
	b.setLocked(Open)
}

func (b *Breaker) setLocked(to State) {
	from := b.state
	if from == to {
		return
	}
	b.state = to
	if b.onChange != nil {
		b.onChange(b.name, from, to)
	}
}
