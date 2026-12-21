// Package auth implements the page login: a bcrypt password check, a signed
// session cookie and a per-IP failed-login limit.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	cookieName   = "cctv_session"
	rememberTTL  = 30 * 24 * time.Hour
	sessionTTL   = 12 * time.Hour
	maxFails     = 5
	failWindow   = 5 * time.Minute
	maxLoginBody = 4 << 10
	minKeyLen    = 32
	bcryptCost   = 10
	minPassword  = 8
	maxPassword  = 72 // bcrypt limit, in bytes
)

// SaveFunc persists the page password hash and the session key together.
type SaveFunc func(hash string, key []byte) error

// Auth checks the page password and issues/validates session cookies.
type Auth struct {
	save SaveFunc
	now  func() time.Time

	// Logf receives diagnostics ("auth: <op>: <err>"; never a password, hash
	// or key). Nil = silent. Set before use.
	Logf func(format string, args ...any)

	mu    sync.Mutex
	hash  string // empty while setup is needed
	key   []byte
	fails map[string][]time.Time // client host -> failed attempt times within failWindow
}

// New returns an Auth. hash is the bcrypt hash text (PAGE_PASSWORD_HASH); an
// empty hash means setup mode. key is the HMAC key as raw bytes: the caller
// hex-decodes SESSION_KEY first. It returns an error if key is shorter than
// 32 bytes. save may be nil only where no password is ever set or changed
// (tests): setup and change then answer 500 save_failed.
func New(hash string, key []byte, save SaveFunc, now func() time.Time) (*Auth, error) {
	if len(key) < minKeyLen {
		return nil, errors.New("auth: session key must be at least 32 bytes")
	}
	if now == nil {
		now = time.Now
	}
	return &Auth{hash: hash, key: key, save: save, now: now, fails: map[string][]time.Time{}}, nil
}

// SetupNeeded reports whether no page password has been set yet.
func (a *Auth) SetupNeeded() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hash == ""
}

func (a *Auth) state() (hash string, key []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hash, a.key
}

// HashPassword returns a bcrypt (cost 10) hash of pw.
func HashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(h), err
}

func writeJSON(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
}

func clientHost(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// reserve atomically prunes expired entries (keeping the map bounded), then
// either refuses (host has used up its attempts) or records a pending failure
// for this attempt. The caller must call release if the password turns out
// to be right. The slow bcrypt compare happens outside the lock, so
// concurrent guesses are counted before they are checked.
func (a *Auth) reserve(host string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for h, ts := range a.fails {
		kept := ts[:0]
		for _, t := range ts {
			if now.Sub(t) < failWindow {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(a.fails, h)
		} else {
			a.fails[h] = kept
		}
	}
	if len(a.fails[host]) >= maxFails {
		return false
	}
	a.fails[host] = append(a.fails[host], now)
	return true
}

// release removes the pending failure reserved at now (successful login).
func (a *Auth) release(host string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ts := a.fails[host]
	for i, t := range ts {
		if t.Equal(now) {
			ts = append(ts[:i], ts[i+1:]...)
			break
		}
	}
	if len(ts) == 0 {
		delete(a.fails, host)
	} else {
		a.fails[host] = ts
	}
}

func signWith(key []byte, expiry string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(expiry))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// HandleLogin handles POST /api/login.
func (a *Auth) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	now := a.now()
	host := clientHost(r)
	if !a.reserve(host, now) {
		writeJSON(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	var body struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, "bad_request")
		return
	}
	hash, key := a.state()
	if hash == "" {
		writeJSON(w, http.StatusUnauthorized, "setup_needed")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(body.Password)) != nil {
		writeJSON(w, http.StatusUnauthorized, "wrong_password")
		return
	}
	a.release(host, now)
	ttl := sessionTTL
	if body.Remember {
		ttl = rememberTTL
	}
	a.issue(w, key, now, now.Add(ttl))
	w.WriteHeader(http.StatusNoContent)
}

// issue sets a session cookie expiring at exp, signed with key. A session
// that lasts longer than sessionTTL is a remembered one and gets a persistent
// cookie (Max-Age/Expires); other sessions end with the browser.
func (a *Auth) issue(w http.ResponseWriter, key []byte, now, exp time.Time) {
	e := strconv.FormatInt(exp.Unix(), 10)
	c := &http.Cookie{
		Name:     cookieName,
		Value:    e + "." + signWith(key, e),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
	if exp.Sub(now) > sessionTTL {
		c.MaxAge = int(exp.Sub(now) / time.Second)
		c.Expires = exp
	}
	http.SetCookie(w, c)
}

// HandleLogout clears the session cookie.
func (a *Auth) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// session returns the expiry of the request's valid session cookie.
func (a *Auth) session(r *http.Request) (time.Time, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return time.Time{}, false
	}
	exp, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return time.Time{}, false
	}
	_, key := a.state()
	if !hmac.Equal([]byte(sig), []byte(signWith(key, exp))) {
		return time.Time{}, false
	}
	ts, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || a.now().Unix() >= ts {
		return time.Time{}, false
	}
	return time.Unix(ts, 0), true
}

// Require lets a request through only with a valid, unexpired session cookie.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.SetupNeeded() {
			writeJSON(w, http.StatusUnauthorized, "setup_needed")
			return
		}
		if _, ok := a.session(r); !ok {
			writeJSON(w, http.StatusUnauthorized, "login_required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Auth) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

// saveLocked calls save; the caller holds a.mu.
func (a *Auth) saveLocked(op, hash string, key []byte) bool {
	if a.save == nil {
		a.logf("auth: %s: no save function", op)
		return false
	}
	if err := a.save(hash, key); err != nil {
		a.logf("auth: %s: save: %v", op, err)
		return false
	}
	return true
}

func writeField(w http.ResponseWriter, code int, msg, field string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"error":"` + msg + `","field":"` + field + `"}`))
}

func newKey() ([]byte, error) {
	k := make([]byte, 32)
	_, err := rand.Read(k)
	return k, err
}

// HandleSetup serves GET /api/setup ({"needed":bool}) and POST /api/setup
// ({password, remember}), which sets the first page password. The home-network
// check is the server's middleware, not done here.
func (a *Auth) HandleSetup(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		if a.SetupNeeded() {
			_, _ = w.Write([]byte(`{"needed":true}`))
		} else {
			_, _ = w.Write([]byte(`{"needed":false}`))
		}
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	var body struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !a.SetupNeeded() {
		writeJSON(w, http.StatusConflict, "already_set")
		return
	}
	if utf8.RuneCountInString(body.Password) < minPassword {
		writeField(w, http.StatusBadRequest, "too_short", "password")
		return
	}
	if len(body.Password) > maxPassword {
		writeField(w, http.StatusBadRequest, "too_long", "password")
		return
	}
	hash, err := HashPassword(body.Password) // slow: outside the lock
	if err != nil {
		a.logf("auth: setup: hash: %v", err)
		writeJSON(w, http.StatusInternalServerError, "save_failed")
		return
	}
	now := a.now()
	a.mu.Lock()
	if a.hash != "" { // lost the race
		a.mu.Unlock()
		writeJSON(w, http.StatusConflict, "already_set")
		return
	}
	// A fresh key, so sessions signed with an older key stay dead after a
	// password reset.
	key, err := newKey()
	if err != nil {
		a.mu.Unlock()
		a.logf("auth: setup: key: %v", err)
		writeJSON(w, http.StatusInternalServerError, "save_failed")
		return
	}
	if !a.saveLocked("setup", hash, key) {
		a.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, "save_failed")
		return
	}
	a.hash, a.key = hash, key
	a.mu.Unlock()
	ttl := sessionTTL
	if body.Remember {
		ttl = rememberTTL
	}
	a.issue(w, key, now, now.Add(ttl))
	w.WriteHeader(http.StatusNoContent)
}

// HandleChangePassword handles POST /api/password {current, new}. It needs a
// valid session, rotates the session key (so every other session ends) and
// answers with a fresh cookie that keeps the current session's expiry.
func (a *Auth) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	exp, ok := a.session(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, "login_required")
		return
	}
	now := a.now()
	host := clientHost(r)
	if !a.reserve(host, now) {
		writeJSON(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, "bad_request")
		return
	}
	oldHash, _ := a.state()
	if oldHash == "" {
		writeJSON(w, http.StatusUnauthorized, "setup_needed")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(oldHash), []byte(body.Current)) != nil {
		writeField(w, http.StatusUnauthorized, "wrong_password", "current")
		return
	}
	a.release(host, now)
	if utf8.RuneCountInString(body.New) < minPassword {
		writeField(w, http.StatusBadRequest, "too_short", "new")
		return
	}
	if len(body.New) > maxPassword {
		writeField(w, http.StatusBadRequest, "too_long", "new")
		return
	}
	hash, err := HashPassword(body.New) // slow: outside the lock
	if err != nil {
		a.logf("auth: change: hash: %v", err)
		writeJSON(w, http.StatusInternalServerError, "save_failed")
		return
	}
	key, err := newKey()
	if err != nil {
		a.logf("auth: change: key: %v", err)
		writeJSON(w, http.StatusInternalServerError, "save_failed")
		return
	}
	a.mu.Lock()
	if a.hash != oldHash { // changed meanwhile by another request
		a.mu.Unlock()
		writeJSON(w, http.StatusConflict, "conflict")
		return
	}
	if !a.saveLocked("change", hash, key) {
		a.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, "save_failed")
		return
	}
	a.hash, a.key = hash, key
	a.mu.Unlock()
	a.issue(w, key, now, exp)
	w.WriteHeader(http.StatusNoContent)
}
