package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatal(key + " nije postavljen")
	}
	return v
}

func mustEnvInt(key string) int {
	n, err := strconv.Atoi(mustEnv(key))
	if err != nil || n <= 0 {
		log.Fatal(key + " mora biti pozitivan ceo broj")
	}
	return n
}

func clientIP(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

func proxyTo(target string) http.Handler {
	u, err := url.Parse(target)
	if err != nil {
		log.Fatal(err)
	}
	return httputil.NewSingleHostReverseProxy(u)
}

// ---------- Otpornost na otkaze (2.6) ----------

// Circuit breaker: posle `threshold` uzastopnih grešaka prestaje da zove servis
// na `openFor`, pa pusti jedan probni zahtev.
type breaker struct {
	mu        sync.Mutex
	state     string // "closed", "open", "half-open"
	failures  int
	openedAt  time.Time
	trial     bool
	threshold int
	openFor   time.Duration
	name      string
}

func newBreaker(name string, threshold int, openFor time.Duration) *breaker {
	return &breaker{state: "closed", threshold: threshold, openFor: openFor, name: name}
}

func (b *breaker) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case "open":
		if time.Since(b.openedAt) >= b.openFor {
			b.state = "half-open"
			b.trial = true
			log.Println("Circuit breaker poluotvoren (probni zahtev):", b.name)
			return true
		}
		return false
	case "half-open":
		if b.trial {
			return false
		}
		b.trial = true
		return true
	}
	return true
}

func (b *breaker) success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != "closed" {
		log.Println("Circuit breaker zatvoren (servis radi):", b.name)
	}
	b.state = "closed"
	b.failures = 0
	b.trial = false
}

func (b *breaker) failure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.trial = false
	b.failures++
	if b.state == "half-open" || b.failures >= b.threshold {
		b.state = "open"
		b.openedAt = time.Now()
		log.Println("Circuit breaker otvoren:", b.name)
	}
}

// Klijent je sam prekinuo zahtev, to nije greška servisa.
func (b *breaker) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.trial = false
}

// Fallback: jasan odgovor kad servis nije dostupan.
func fallback(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "15")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(map[string]string{
		"error": "servis " + name + " trenutno nije dostupan, pokušajte kasnije",
	})
}

// Proxy ka servisu sa podešenim HTTP klijentom, timeout-om, fallback-om i circuit breaker-om.
func newUpstream(name, target string, timeout time.Duration, br *breaker) http.Handler {
	u, err := url.Parse(target)
	if err != nil {
		log.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)

	// 2.6.1: konfiguracija HTTP klijenta
	proxy.Transport = &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: timeout,
	}

	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			br.failure()
		} else {
			br.success()
		}
		return nil
	}

	// 2.6.3: fallback kad servis ne odgovori
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if errors.Is(err, context.Canceled) {
			br.release()
			return
		}
		br.failure()
		log.Println("Servis nije odgovorio:", name)
		fallback(w, name)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 2.6.4: circuit breaker
		if !br.allow() {
			log.Println("Circuit breaker otvoren, zahtev odbijen:", name)
			fallback(w, name)
			return
		}
		// 2.6.2: timeout na nivou zahteva
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		proxy.ServeHTTP(w, r.WithContext(ctx))
	})
}

func withCORS(next http.Handler, origin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- Ograničenje broja zahteva ----------

type visitor struct {
	count       int
	windowStart time.Time
}

type rateLimiter struct {
	mu       sync.Mutex
	visitors map[string]*visitor
	max      int
	window   time.Duration
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	rl := &rateLimiter{visitors: map[string]*visitor{}, max: max, window: window}
	go func() {
		for range time.Tick(window) {
			rl.mu.Lock()
			for key, v := range rl.visitors {
				if time.Since(v.windowStart) > window {
					delete(rl.visitors, key)
				}
			}
			rl.mu.Unlock()
		}
	}()
	return rl
}

func (rl *rateLimiter) allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	v, ok := rl.visitors[key]
	if !ok || time.Since(v.windowStart) > rl.window {
		rl.visitors[key] = &visitor{count: 1, windowStart: time.Now()}
		return true
	}
	v.count++
	return v.count <= rl.max
}

// Ključ za brojanje: ID korisnika iz tokena ako je prijavljen, inače IP adresa.
func limitKey(r *http.Request, secret []byte) string {
	if tokenStr, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && tokenStr != "" {
		if claims, valid := parseToken(secret, tokenStr); valid {
			return "user:" + claims.Subject
		}
	}
	return "ip:" + clientIP(r)
}

func withRateLimit(next http.Handler, rl *rateLimiter, secret []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := limitKey(r, secret)
		if !rl.allow(key) {
			log.Println("Ograničenje zahteva: blokiran klijent", key)
			w.Header().Set("Retry-After", strconv.Itoa(int(rl.window.Seconds())))
			http.Error(w, "previše zahteva, pokušajte kasnije", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- Provera JWT tokena ----------

type tokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

func parseToken(secret []byte, tokenStr string) (*tokenClaims, bool) {
	claims := &tokenClaims{}
	t, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (interface{}, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil || !t.Valid || claims.Subject == "" {
		return nil, false
	}
	return claims, true
}

// Zahtev prolazi samo sa važećim tokenom. ID korisnika uzimamo iz tokena,
// a sve što klijent sam upiše kao userId se prepisuje.
func withAuth(next http.Handler, secret []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Klijent ne sme sam da postavlja ova zaglavlja.
		r.Header.Del("X-User-Id")
		r.Header.Del("X-User-Role")

		tokenStr, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tokenStr == "" {
			log.Println("Neuspela kontrola pristupa: zahtev bez tokena, ip", clientIP(r))
			http.Error(w, "potrebna je prijava", http.StatusUnauthorized)
			return
		}

		claims, valid := parseToken(secret, tokenStr)
		if !valid {
			log.Println("Neuspela kontrola pristupa: nevalidan ili istekao token, ip", clientIP(r))
			http.Error(w, "sesija nije važeća", http.StatusUnauthorized)
			return
		}

		q := r.URL.Query()
		q.Set("userId", claims.Subject)
		r.URL.RawQuery = q.Encode()
		r.Header.Set("X-User-Id", claims.Subject)
		r.Header.Set("X-User-Role", claims.Role)

		next.ServeHTTP(w, r)
	})
}

// Files servis očekuje "ownerId". Vrednost uvek uzimamo iz tokena,
// a ono što klijent pošalje se prepisuje.
func withOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner := r.Header.Get("X-User-Id")

		q := r.URL.Query()
		q.Set("ownerId", owner)
		r.URL.RawQuery = q.Encode()

		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "application/json") {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				http.Error(w, "neispravan zahtev", http.StatusBadRequest)
				return
			}
			if len(bytes.TrimSpace(body)) > 0 {
				var m map[string]any
				if err := json.Unmarshal(body, &m); err != nil {
					http.Error(w, "neispravan zahtev", http.StatusBadRequest)
					return
				}
				m["ownerId"] = owner
				body, _ = json.Marshal(m)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r.Header.Set("Content-Length", strconv.Itoa(len(body)))
		}

		next.ServeHTTP(w, r)
	})
}

func main() {
	port := mustEnv("PORT")
	notificationsURL := mustEnv("NOTIFICATIONS_URL")
	corsOrigin := mustEnv("CORS_ORIGIN")
	usersURL := mustEnv("USERS_URL")
	filesURL := mustEnv("FILES_URL")
	rateMax := mustEnvInt("RATE_LIMIT_MAX")
	rateWindow := time.Duration(mustEnvInt("RATE_LIMIT_WINDOW_SECONDS")) * time.Second
	timeout := time.Duration(mustEnvInt("UPSTREAM_TIMEOUT_SECONDS")) * time.Second
	filesTimeout := time.Duration(mustEnvInt("FILES_TIMEOUT_SECONDS")) * time.Second
	cbThreshold := mustEnvInt("CB_FAILURE_THRESHOLD")
	cbOpenFor := time.Duration(mustEnvInt("CB_OPEN_SECONDS")) * time.Second

	jwtSecret := []byte(mustEnv("JWT_SECRET"))
	if len(jwtSecret) < 32 {
		log.Fatal("JWT_SECRET je prekratak (najmanje 32 znaka)")
	}

	notifications := withAuth(http.StripPrefix("/api",
		newUpstream("notifications", notificationsURL, timeout, newBreaker("notifications", cbThreshold, cbOpenFor))), jwtSecret)

	users := newUpstream("users", usersURL, timeout, newBreaker("users", cbThreshold, cbOpenFor))

	files := withAuth(withOwner(http.StripPrefix("/api/files",
		newUpstream("files", filesURL, filesTimeout, newBreaker("files", cbThreshold, cbOpenFor)))), jwtSecret)

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("api gateway radi"))
	})
	mux.Handle("/api/notifications", notifications)
	mux.Handle("/api/notifications/", notifications)
	mux.Handle("/api/users/", users)
	mux.Handle("/api/files/", files)

	limiter := newRateLimiter(rateMax, rateWindow)
	handler := withCORS(withRateLimit(mux, limiter, jwtSecret), corsOrigin)

	log.Println("API gateway pokrenut na portu", port)
	log.Fatal(http.ListenAndServe(":"+port, handler))
}
