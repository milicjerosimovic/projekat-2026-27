package mail

import (
	"crypto/tls"
	"errors"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"users-service/internal/resilience"
)

var ErrUnavailable = errors.New("servis za imejl trenutno nije dostupan")

type Mailer interface {
	Send(to, subject, body string) error
}

type SMTP struct {
	host, port, user, pass, from string
	timeout                      time.Duration
}

func NewSMTP(host, port, user, pass, from string, timeout time.Duration) *SMTP {
	return &SMTP{host: host, port: port, user: user, pass: pass, from: from, timeout: timeout}
}

func (s *SMTP) Send(to, subject, body string) error {
	if strings.ContainsAny(to+subject+s.from, "\r\n") {
		return errors.New("neispravna vrednost zaglavlja")
	}
	msg := "From: " + s.from + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n\r\n" +
		body

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(s.host, s.port), s.timeout)
	if err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Now().Add(s.timeout)); err != nil {
		conn.Close()
		return err
	}
	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		conn.Close()
		return err
	}
	defer client.Close()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if s.user != "" {
		if err := client.Auth(smtp.PlainAuth("", s.user, s.pass, s.host)); err != nil {
			return err
		}
	}
	if err := client.Mail(s.from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

type Resilient struct {
	inner   Mailer
	breaker *resilience.Breaker
}

func NewResilient(inner Mailer, breaker *resilience.Breaker) *Resilient {
	return &Resilient{inner: inner, breaker: breaker}
}

func (r *Resilient) CircuitState() string {
	return r.breaker.State().String()
}

func (r *Resilient) Send(to, subject, body string) error {
	var sendErr error
	err := r.breaker.Execute(func() error {
		sendErr = r.inner.Send(to, subject, body)
		var protocolErr *textproto.Error
		if errors.As(sendErr, &protocolErr) {
			return nil
		}
		return sendErr
	})
	if errors.Is(err, resilience.ErrOpen) {
		return ErrUnavailable
	}
	if err != nil {
		return err
	}
	return sendErr
}
