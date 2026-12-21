package auth

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const testPW = "test-page-password-not-real"

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTest(t *testing.T) (*Auth, *clock) {
	t.Helper()
	h, err := HashPassword(testPW)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	a, err := New(h, []byte("0123456789abcdef0123456789abcdef"), nil, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return a, c
}

func login(a *Auth, remote, pw string, remember bool) *httptest.ResponseRecorder {
	body := `{"password":"` + pw + `","remember":` + map[bool]string{true: "true", false: "false"}[remember] + `}`
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	r.RemoteAddr = remote
	w := httptest.NewRecorder()
	a.HandleLogin(w, r)
	return w
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "cctv_session" {
			return c
		}
	}
	t.Fatal("no cctv_session cookie")
	return nil
}

func TestLoginOK(t *testing.T) {
	a, _ := newTest(t)
	w := login(a, "10.0.0.1:1111", testPW, true)
	if w.Code != 204 {
		t.Fatalf("code %d", w.Code)
	}
	c := sessionCookie(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != 2592000 {
		t.Fatalf("flags: %+v", c)
	}
	w = login(a, "10.0.0.2:1", testPW, false)
	c = sessionCookie(t, w)
	if c.MaxAge != 0 || !c.HttpOnly {
		t.Fatalf("non-remember must be a session cookie: %+v", c)
	}
}

func TestLoginWrong(t *testing.T) {
	a, _ := newTest(t)
	w := login(a, "10.0.0.1:1", "nope", false)
	if w.Code != 401 || !strings.Contains(w.Body.String(), `"wrong_password"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("cookie set on failure")
	}
}

func TestLoginMethodAndSize(t *testing.T) {
	a, _ := newTest(t)
	w := httptest.NewRecorder()
	a.HandleLogin(w, httptest.NewRequest(http.MethodGet, "/api/login", nil))
	if w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"`+strings.Repeat("a", 10000)+`"}`))
	r.RemoteAddr = "10.0.0.1:1"
	w = httptest.NewRecorder()
	a.HandleLogin(w, r)
	if w.Code != 400 && w.Code != 413 {
		t.Fatalf("oversize: %d", w.Code)
	}
}

func TestRequire(t *testing.T) {
	a, clk := newTest(t)
	called := 0
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called++; w.WriteHeader(200) }))
	do := func(c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do(nil); w.Code != 401 || !strings.Contains(w.Body.String(), `"login_required"`) {
		t.Fatalf("no cookie: %d %s", w.Code, w.Body)
	}
	c := sessionCookie(t, login(a, "10.0.0.1:1", testPW, false))
	if w := do(c); w.Code != 200 || called != 1 {
		t.Fatalf("valid: %d called=%d", w.Code, called)
	}
	bad := *c
	bad.Value = c.Value[:len(c.Value)-2] + "AA"
	if c.Value == bad.Value {
		bad.Value = c.Value[:len(c.Value)-2] + "BB"
	}
	if w := do(&bad); w.Code != 401 {
		t.Fatalf("tampered sig: %d", w.Code)
	}
	// Extending the expiry while keeping the old signature must fail.
	parts := strings.SplitN(c.Value, ".", 2)
	ext := *c
	ext.Value = "9999999999." + parts[1]
	if w := do(&ext); w.Code != 401 {
		t.Fatalf("tampered expiry: %d", w.Code)
	}
	if w := do(&http.Cookie{Name: "cctv_session", Value: "garbage"}); w.Code != 401 {
		t.Fatalf("garbage: %d", w.Code)
	}
	clk.t = clk.t.Add(12*time.Hour + time.Second)
	if w := do(c); w.Code != 401 {
		t.Fatalf("expired: %d", w.Code)
	}
	if called != 1 {
		t.Fatalf("next called %d times", called)
	}
}

func TestRememberLasts30Days(t *testing.T) {
	a, clk := newTest(t)
	c := sessionCookie(t, login(a, "10.0.0.1:1", testPW, true))
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	try := func() int {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	clk.t = clk.t.Add(29 * 24 * time.Hour)
	if try() != 200 {
		t.Fatal("should be valid at 29 days")
	}
	clk.t = clk.t.Add(2 * 24 * time.Hour)
	if try() != 401 {
		t.Fatal("should be expired at 31 days")
	}
}

func TestLogout(t *testing.T) {
	a, _ := newTest(t)
	w := httptest.NewRecorder()
	a.HandleLogout(w, httptest.NewRequest(http.MethodPost, "/api/logout", nil))
	if w.Code != 204 {
		t.Fatalf("%d", w.Code)
	}
	c := sessionCookie(t, w)
	if c.MaxAge >= 0 || c.Value != "" {
		t.Fatalf("not cleared: %+v", c)
	}
}

func TestRateLimit(t *testing.T) {
	a, clk := newTest(t)
	for i := 0; i < 5; i++ {
		if w := login(a, "10.0.0.1:1000", "bad", false); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	// Different source port, same host: still blocked, even with the right password.
	w := login(a, "10.0.0.1:2000", testPW, false)
	if w.Code != 429 || !strings.Contains(w.Body.String(), `"too_many_attempts"`) {
		t.Fatalf("sixth: %d %s", w.Code, w.Body)
	}
	if w := login(a, "10.0.0.2:1000", testPW, false); w.Code != 204 {
		t.Fatalf("other IP: %d", w.Code)
	}
	clk.t = clk.t.Add(5*time.Minute + time.Second)
	if w := login(a, "10.0.0.1:3000", testPW, false); w.Code != 204 {
		t.Fatalf("after window: %d", w.Code)
	}
}

func TestRateLimitMapIsPruned(t *testing.T) {
	a, clk := newTest(t)
	for i := 0; i < 50; i++ {
		login(a, "10.1.0."+string(rune('0'+i%10))+string(rune('0'+i/10))+":1", "bad", false)
	}
	clk.t = clk.t.Add(6 * time.Minute)
	login(a, "10.9.9.9:1", "bad", false)
	a.mu.Lock()
	n := len(a.fails)
	a.mu.Unlock()
	if n != 1 {
		t.Fatalf("map not pruned: %d entries", n)
	}
}

func TestNewRejectsShortKey(t *testing.T) {
	if _, err := New("x", make([]byte, 31), nil, nil); err == nil {
		t.Fatal("31-byte key accepted")
	}
	if _, err := New("x", make([]byte, 32), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLogoutRejectsGET(t *testing.T) {
	a, _ := newTest(t)
	w := httptest.NewRecorder()
	a.HandleLogout(w, httptest.NewRequest(http.MethodGet, "/api/logout", nil))
	if w.Code != 405 {
		t.Fatalf("%d", w.Code)
	}
}

func TestConcurrentGuessesAreLimited(t *testing.T) {
	a, _ := newTest(t)
	var wg sync.WaitGroup
	codes := make(chan int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- login(a, "10.0.0.1:1", "bad", false).Code
		}()
	}
	wg.Wait()
	close(codes)
	n401, n429 := 0, 0
	for c := range codes {
		switch c {
		case 401:
			n401++
		case 429:
			n429++
		default:
			t.Fatalf("unexpected %d", c)
		}
	}
	if n401 != 5 || n429 != 15 {
		t.Fatalf("401=%d 429=%d, want 5/15", n401, n429)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.fails["10.0.0.1"]) != 5 {
		t.Fatalf("fails=%d", len(a.fails["10.0.0.1"]))
	}
}

func TestSuccessReleasesReservation(t *testing.T) {
	a, _ := newTest(t)
	for i := 0; i < 10; i++ {
		if w := login(a, "10.0.0.1:1", testPW, false); w.Code != 204 {
			t.Fatalf("login %d: %d", i, w.Code)
		}
	}
}

// saver records what save was called with.
type saver struct {
	mu    sync.Mutex
	calls int
	hash  string
	key   []byte
	err   error
}

func (s *saver) save(hash string, key []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.err != nil {
		return s.err
	}
	s.hash, s.key = hash, append([]byte(nil), key...)
	return nil
}

var testKey = []byte("0123456789abcdef0123456789abcdef")

func newSetup(t *testing.T) (*Auth, *saver, *clock) {
	t.Helper()
	s := &saver{}
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	a, err := New("", testKey, s.save, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return a, s, c
}

func post(h http.HandlerFunc, path, remote, body string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.RemoteAddr = remote
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func setupBody(pw string) string { return `{"password":"` + pw + `","remember":false}` }

func TestSetupOnlyOnce(t *testing.T) {
	a, s, _ := newSetup(t)
	if !a.SetupNeeded() {
		t.Fatal("setup should be needed")
	}
	g := httptest.NewRecorder()
	a.HandleSetup(g, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
	if g.Code != 200 || !strings.Contains(g.Body.String(), `"needed":true`) {
		t.Fatalf("GET: %d %s", g.Code, g.Body)
	}
	w := post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(testPW), nil)
	if w.Code != 204 {
		t.Fatalf("code %d %s", w.Code, w.Body)
	}
	c := sessionCookie(t, w)
	if s.calls != 1 || s.hash == "" || a.SetupNeeded() {
		t.Fatalf("save calls=%d needed=%v", s.calls, a.SetupNeeded())
	}
	w = post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody("another-password"), nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"already_set"`) {
		t.Fatalf("second: %d %s", w.Code, w.Body)
	}
	g = httptest.NewRecorder()
	a.HandleSetup(g, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
	if !strings.Contains(g.Body.String(), `"needed":false`) {
		t.Fatalf("GET after: %s", g.Body)
	}
	if w := login(a, "10.0.0.1:2", testPW, false); w.Code != 204 {
		t.Fatalf("login after setup: %d", w.Code)
	}
	// The setup cookie is a valid session.
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("setup cookie: %d", rec.Code)
	}
}

func TestSetupRace(t *testing.T) {
	a, s, _ := newSetup(t)
	const n = 10
	codes := make([]int, n)
	pws := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		pws[i] = "race-password-" + strings.Repeat("x", i+1)
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(pws[i]), nil).Code
		}(i)
	}
	wg.Wait()
	winner := -1
	for i, c := range codes {
		switch c {
		case 204:
			if winner != -1 {
				t.Fatalf("two winners: %v", codes)
			}
			winner = i
		case 409:
		default:
			t.Fatalf("unexpected code %d", c)
		}
	}
	if winner == -1 {
		t.Fatalf("no winner: %v", codes)
	}
	if s.calls != 1 || bcrypt.CompareHashAndPassword([]byte(s.hash), []byte(pws[winner])) != nil {
		t.Fatalf("save calls=%d, stored hash not the winner's", s.calls)
	}
	if w := login(a, "10.0.0.1:2", pws[winner], false); w.Code != 204 {
		t.Fatalf("winner login: %d", w.Code)
	}
}

func TestSetupTooShort(t *testing.T) {
	a, s, _ := newSetup(t)
	w := post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody("short"), nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"too_short"`) || !strings.Contains(w.Body.String(), `"field":"password"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if s.calls != 0 || !a.SetupNeeded() {
		t.Fatal("must stay in setup mode")
	}
}

func TestSetupSaveFails(t *testing.T) {
	a, s, _ := newSetup(t)
	s.err = errors.New("disk full")
	w := post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(testPW), nil)
	if w.Code != 500 || !strings.Contains(w.Body.String(), `"save_failed"`) || !a.SetupNeeded() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestSetupNeededBlocksApi(t *testing.T) {
	a, _, _ := newSetup(t)
	called := false
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/cameras", nil))
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), `"setup_needed"`) || called {
		t.Fatalf("require: %d %s", rec.Code, rec.Body)
	}
	if w := login(a, "10.0.0.1:1", "anything-at-all", false); w.Code != 401 || !strings.Contains(w.Body.String(), `"setup_needed"`) {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	a.HandleLogout(w, httptest.NewRequest(http.MethodPost, "/api/logout", nil))
	if w.Code != 204 {
		t.Fatalf("logout: %d", w.Code)
	}
}

func newChange(t *testing.T) (*Auth, *saver, *clock) {
	t.Helper()
	h, err := HashPassword(testPW)
	if err != nil {
		t.Fatal(err)
	}
	s := &saver{}
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	a, err := New(h, testKey, s.save, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return a, s, c
}

func changeBody(cur, nw string) string { return `{"current":"` + cur + `","new":"` + nw + `"}` }

func requireCode(a *Auth, c *http.Cookie) int {
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestChangePasswordRotatesKey(t *testing.T) {
	a, s, _ := newChange(t)
	old := sessionCookie(t, login(a, "10.0.0.1:1", testPW, true))
	const newPW = "a-brand-new-password"
	w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, newPW), old)
	if w.Code != 204 {
		t.Fatalf("code %d %s", w.Code, w.Body)
	}
	fresh := sessionCookie(t, w)
	if requireCode(a, old) != 401 {
		t.Fatal("old cookie still accepted")
	}
	if requireCode(a, fresh) != 200 {
		t.Fatal("new cookie rejected")
	}
	if s.calls != 1 || len(s.key) != 32 || bytes.Equal(s.key, testKey) {
		t.Fatalf("save calls=%d keylen=%d", s.calls, len(s.key))
	}
	if bcrypt.CompareHashAndPassword([]byte(s.hash), []byte(newPW)) != nil {
		t.Fatal("saved hash does not match new password")
	}
	if login(a, "10.0.0.1:2", testPW, false).Code != 401 || login(a, "10.0.0.1:3", newPW, false).Code != 204 {
		t.Fatal("passwords not swapped")
	}
	// A remembered session stays remembered, with the same expiry.
	oe := strings.SplitN(old.Value, ".", 2)[0]
	ne := strings.SplitN(fresh.Value, ".", 2)[0]
	if oe != ne || fresh.MaxAge != 2592000 || fresh.Expires.IsZero() {
		t.Fatalf("expiry old=%s new=%s maxage=%d", oe, ne, fresh.MaxAge)
	}
}

func TestChangePasswordKeepsBrowserSession(t *testing.T) {
	a, _, _ := newChange(t)
	old := sessionCookie(t, login(a, "10.0.0.1:1", testPW, false))
	w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, "a-brand-new-password"), old)
	fresh := sessionCookie(t, w)
	if fresh.MaxAge != 0 || !fresh.Expires.IsZero() {
		t.Fatalf("should be a session cookie: %+v", fresh)
	}
}

func TestChangePasswordNeedsSession(t *testing.T) {
	a, s, _ := newChange(t)
	w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, "a-brand-new-password"), nil)
	if w.Code != 401 || !strings.Contains(w.Body.String(), `"login_required"`) || s.calls != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestChangePasswordWrongCurrentCounts(t *testing.T) {
	a, s, _ := newChange(t)
	c := sessionCookie(t, login(a, "10.0.0.1:1", testPW, false))
	for i := 0; i < 5; i++ {
		w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody("wrong-password", "a-brand-new-password"), c)
		if w.Code != 401 || !strings.Contains(w.Body.String(), `"wrong_password"`) || !strings.Contains(w.Body.String(), `"field":"current"`) {
			t.Fatalf("attempt %d: %d %s", i, w.Code, w.Body)
		}
	}
	w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, "a-brand-new-password"), c)
	if w.Code != 429 || s.calls != 0 {
		t.Fatalf("after 5: %d calls=%d", w.Code, s.calls)
	}
}

func TestChangePasswordTooShort(t *testing.T) {
	a, s, _ := newChange(t)
	c := sessionCookie(t, login(a, "10.0.0.1:1", testPW, false))
	w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, "short"), c)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"new"`) || s.calls != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestChangePasswordSaveFails(t *testing.T) {
	a, s, _ := newChange(t)
	c := sessionCookie(t, login(a, "10.0.0.1:1", testPW, false))
	s.err = errors.New("disk full")
	w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, "a-brand-new-password"), c)
	if w.Code != 500 || !strings.Contains(w.Body.String(), `"save_failed"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if requireCode(a, c) != 200 || login(a, "10.0.0.1:2", testPW, false).Code != 204 {
		t.Fatal("old password/cookie must still work")
	}
}

func TestChangePasswordMethodAndBadJSON(t *testing.T) {
	a, _, _ := newChange(t)
	c := sessionCookie(t, login(a, "10.0.0.1:1", testPW, false))
	r := httptest.NewRequest(http.MethodGet, "/api/password", nil)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	a.HandleChangePassword(w, r)
	if w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Fatalf("GET: %d", w.Code)
	}
	if w := post(a.HandleChangePassword, "/api/password", "10.0.0.1:1", "{nope", c); w.Code != 400 || !strings.Contains(w.Body.String(), `"bad_request"`) {
		t.Fatalf("bad json: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	a.HandleSetup(w, httptest.NewRequest(http.MethodPut, "/api/setup", nil))
	if w.Code != 405 {
		t.Fatalf("setup PUT: %d", w.Code)
	}
}

func TestSetupRotatesKey(t *testing.T) {
	a, s, _ := newSetup(t)
	// A cookie signed with the starting key, as a remembered session from before a reset.
	exp := strconv.FormatInt(1_800_000_000+3600, 10)
	old := &http.Cookie{Name: cookieName, Value: exp + "." + signWith(testKey, exp)}
	w := post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(testPW), nil)
	if w.Code != 204 {
		t.Fatalf("code %d", w.Code)
	}
	if len(s.key) != 32 || bytes.Equal(s.key, testKey) {
		t.Fatal("setup must save a fresh 32-byte key")
	}
	if requireCode(a, old) != 401 {
		t.Fatal("old-key cookie accepted after setup")
	}
	if requireCode(a, sessionCookie(t, w)) != 200 {
		t.Fatal("new cookie rejected")
	}
}

func TestPasswordTooLong(t *testing.T) {
	long := strings.Repeat("a", 73)
	a, s, _ := newSetup(t)
	w := post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(long), nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"too_long"`) || !strings.Contains(w.Body.String(), `"field":"password"`) || s.calls != 0 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	if w := post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(strings.Repeat("a", 72)), nil); w.Code != 204 {
		t.Fatalf("72 bytes: %d %s", w.Code, w.Body)
	}
	b, s2, _ := newChange(t)
	c := sessionCookie(t, login(b, "10.0.0.1:1", testPW, false))
	w = post(b.HandleChangePassword, "/api/password", "10.0.0.1:1", changeBody(testPW, long), c)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"too_long"`) || !strings.Contains(w.Body.String(), `"field":"new"`) || s2.calls != 0 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
}

func TestSaveErrorIsLogged(t *testing.T) {
	a, s, _ := newSetup(t)
	var logs []string
	a.Logf = func(f string, args ...any) { logs = append(logs, fmt.Sprintf(f, args...)) }
	s.err = errors.New("permission denied")
	post(a.HandleSetup, "/api/setup", "10.0.0.1:1", setupBody(testPW), nil)
	if len(logs) != 1 || !strings.Contains(logs[0], "auth: setup: save: permission denied") || strings.Contains(logs[0], testPW) {
		t.Fatalf("logs: %q", logs)
	}
}
