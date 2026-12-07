package mail

import (
	"errors"
	"net/textproto"
	"testing"
	"time"

	"users-service/internal/resilience"
)

type stubMailer struct {
	err   error
	calls int
}

func (s *stubMailer) Send(to, subject, body string) error {
	s.calls++
	return s.err
}

func TestResilientFailsFastWhenOpen(t *testing.T) {
	stub := &stubMailer{err: errors.New("connection refused")}
	r := NewResilient(stub, resilience.NewBreaker("smtp", 2, time.Hour, nil))

	_ = r.Send("a@b.com", "s", "b")
	_ = r.Send("a@b.com", "s", "b")
	if err := r.Send("a@b.com", "s", "b"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("ocekivano ErrUnavailable, dobijeno %v", err)
	}
	if stub.calls != 2 {
		t.Fatalf("treci poziv ne sme da stigne do SMTP-a, pozivi: %d", stub.calls)
	}
	if r.CircuitState() != "open" {
		t.Fatalf("stanje: %s", r.CircuitState())
	}
}

func TestProtocolErrorsDoNotOpenBreaker(t *testing.T) {
	stub := &stubMailer{err: &textproto.Error{Code: 550, Msg: "mailbox unavailable"}}
	r := NewResilient(stub, resilience.NewBreaker("smtp", 1, time.Hour, nil))

	for i := 0; i < 3; i++ {
		var protocolErr *textproto.Error
		if err := r.Send("a@b.com", "s", "b"); !errors.As(err, &protocolErr) {
			t.Fatalf("ocekivana originalna SMTP greska, dobijeno %v", err)
		}
	}
	if r.CircuitState() != "closed" {
		t.Fatal("SMTP odbijanje adrese ne sme da otvori breaker")
	}
}

func TestHeaderInjectionIsRejected(t *testing.T) {
	s := NewSMTP("localhost", "1025", "", "", "noreply@drive.local", time.Second)
	if err := s.Send("a@b.com\r\nBcc: x@y.com", "naslov", "telo"); err == nil {
		t.Fatal("novi red u adresi mora biti odbijen")
	}
}
