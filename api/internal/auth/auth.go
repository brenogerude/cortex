// internal/auth/auth.go
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"cortex/api/internal/auth/sysauth"
)

// Cookie names. A secure request gets the __Host- prefix, which the browser
// only accepts with Secure, Path=/ and no Domain, so no sibling host or
// plain-HTTP page can plant or overwrite it.
const (
	cookieName       = "cortex_session"
	secureCookieName = "__Host-cortex_session"
)

// Session lifetimes. A remembered session gets a persistent cookie; any other
// gets a browser-session cookie (gone when the browser closes) and a shorter
// server-side expiry as a backstop.
const (
	RememberTTL = 30 * 24 * time.Hour
	SessionTTL  = 12 * time.Hour
)

// Token claims. The issuer and audience pin a token to this dashboard; the
// leeway absorbs small clock steps between Cortex processes on one host.
const (
	issuer   = "cortex"
	audience = "cortex-ui"
	leeway   = 30 * time.Second
	// lastSeenEvery bounds session-table writes from ordinary traffic.
	lastSeenEvery = time.Minute
	// renewGrace keeps a renewed token valid briefly, so requests already in
	// flight with it (parallel fetches, the event stream) do not get a 401
	// whose cookie-clear could land after the fresh cookie.
	renewGrace = time.Minute
	uaMax      = 120
)

// Files under the auth dir, all 0600: the key signs tokens, and the session
// table, although it holds only hashes, says who is signed in. legacyKeyFile
// is the HMAC key of the pre-JWT cookies; it is deleted once the JWT key
// exists, so those cookies can never verify again.
const (
	keyFile       = "jwt-key"
	legacyKeyFile = "auth-key"
	sessionsFile  = "auth-sessions.json"
)

// session is one row of the table, keyed by hex sha256(jti) so the file never
// holds anything a browser could present.
type session struct {
	User     string    `json:"user"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"lastSeen"`
	Expires  time.Time `json:"expires"`
	Remember bool      `json:"remember"`
	UA       string    `json:"ua,omitempty"`
	// Next is the key of the row this one was renewed into; such a row only
	// lives out renewGrace and is not listed as a session of its own.
	Next string `json:"next,omitempty"`
}

// claims is the token body: the registered claims plus rem, so a renewal
// keeps the remember choice the user made at login.
type claims struct {
	Rem bool `json:"rem"`
	jwt.RegisteredClaims
}

// SessionInfo describes one signed-in session for a security page. ID is a
// prefix of the table key: enough to revoke it, useless as a credential.
type SessionInfo struct {
	ID       string    `json:"id"`
	User     string    `json:"user"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"lastSeen"`
	Expires  time.Time `json:"expires"`
	Remember bool      `json:"remember"`
	UA       string    `json:"ua"`
	Current  bool      `json:"current"`
}

// Manager handles login and JWT sessions. A token is accepted only when its
// HS256 signature, its claims and its session-table row all check out: the
// signature makes forgery impossible, the row makes revocation immediate. The
// key and table live on disk when a dir is given, so a restart or redeploy
// keeps everyone signed in, and every Cortex process on the host shares them
// (browsers key the cookie by host, not port).
type Manager struct {
	v      sysauth.Verifier
	skip   bool
	secure func(*http.Request) bool
	now    func() time.Time
	key    []byte
	dir    string // "" = memory only: a restart signs everyone out
	limit  *Limiter

	mu   sync.Mutex
	sess map[string]session
	// Stat of the table file as last read or written; a change means another
	// process wrote it, and its logout or revoke-all must apply here too.
	fileMod time.Time
	fileLen int64
}

// Option configures a Manager.
type Option func(*Manager)

// WithSkipAuth bypasses the gate (dev on loopback, and the internal mTLS
// engine, where the peer certificate is the credential).
func WithSkipAuth(skip bool) Option { return func(m *Manager) { m.skip = skip } }

// WithSecure decides per request whether the cookie is Secure (and so takes
// the __Host- name). Default: the request arrived over TLS.
func WithSecure(f func(*http.Request) bool) Option { return func(m *Manager) { m.secure = f } }

// WithClock replaces time.Now (tests).
func WithClock(f func() time.Time) Option { return func(m *Manager) { m.now = f } }

func newManager(v sysauth.Verifier, dir string, opts []Option) *Manager {
	m := &Manager{
		v:      v,
		dir:    dir,
		now:    time.Now,
		secure: func(r *http.Request) bool { return r.TLS != nil },
		sess:   map[string]session{},
	}
	for _, o := range opts {
		o(m)
	}
	m.limit = NewLimiter(m.now)
	return m
}

// NewMemory returns a manager with a random key and an in-memory table: a
// restart signs everyone out. Tests and the internal engine use it.
func NewMemory(v sysauth.Verifier, opts ...Option) *Manager {
	m := newManager(v, "", opts)
	m.key = randomBytes(32)
	return m
}

// Open loads (or creates) the signing key and session table from dir, so
// sessions survive restarts and redeploys.
func Open(dir string, v sysauth.Verifier, opts ...Option) (*Manager, error) {
	if dir == "" {
		return nil, errors.New("auth dir: empty path")
	}
	m := newManager(v, dir, opts)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("auth dir: %w", err)
	}
	key, err := loadOrCreateKey(filepath.Join(dir, keyFile))
	if err != nil {
		return nil, err
	}
	m.key = key
	if err := os.Remove(filepath.Join(dir, legacyKeyFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("auth: remove legacy key: %v", err)
	}
	m.mu.Lock()
	m.loadLocked()
	if m.pruneLocked() {
		m.saveLocked()
	}
	m.mu.Unlock()
	return m, nil
}

func loadOrCreateKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		key, derr := hex.DecodeString(strings.TrimSpace(string(b)))
		if derr == nil && len(key) >= 32 {
			return key, nil
		}
	}
	key := randomBytes(32)
	if err := writeFileAtomic(path, []byte(hex.EncodeToString(key))); err != nil {
		return nil, fmt.Errorf("auth key: %w", err)
	}
	return key, nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // no entropy: nothing secure can be issued
	}
	return b
}

func hashJTI(jti string) string {
	h := sha256.Sum256([]byte(jti))
	return hex.EncodeToString(h[:])
}

func ttlFor(remember bool) time.Duration {
	if remember {
		return RememberTTL
	}
	return SessionTTL
}

// SkipAuth reports whether auth is bypassed (dev/kiosk mode).
func (m *Manager) SkipAuth() bool { return m.skip }

// Limiter is the login brute-force limiter of this manager's routes.
func (m *Manager) Limiter() *Limiter { return m.limit }

// Login checks the credentials against the host's accounts. The error is
// opaque (sysauth.ErrDenied); the verifier logs the real reason.
func (m *Manager) Login(ctx context.Context, user, pass string) error {
	if m.v == nil {
		return sysauth.ErrDenied
	}
	return m.v.Verify(ctx, user, pass)
}

// Issue signs a new token for user and records its session.
func (m *Manager) Issue(user string, remember bool, ua string) (token string, exp time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	m.pruneLocked()
	token, exp, _ = m.issueLocked(user, remember, ua, m.now())
	m.saveLocked()
	return token, exp
}

// issueLocked signs a token and adds its row, returning the row key too; the
// caller saves.
func (m *Manager) issueLocked(user string, remember bool, ua string, now time.Time) (string, time.Time, string) {
	jti := base64.RawURLEncoding.EncodeToString(randomBytes(16))
	now = now.Truncate(time.Second) // NumericDate has second precision
	exp := now.Add(ttlFor(remember))
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		Rem: remember,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Audience:  jwt.ClaimStrings{audience},
			Subject:   user,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	})
	signed, err := tok.SignedString(m.key)
	if err != nil {
		panic(err) // HS256 over a byte key cannot fail
	}
	k := hashJTI(jti)
	m.sess[k] = session{User: user, Created: now, LastSeen: now, Expires: exp, Remember: remember, UA: clipUA(ua)}
	return signed, exp, k
}

func clipUA(ua string) string {
	if len(ua) > uaMax {
		ua = ua[:uaMax]
	}
	return strings.ToValidUTF8(ua, "") // the cut may split a rune
}

// parse verifies a token's signature and claims. It pins HS256, so "none"
// and asymmetric algorithms (key confusion) are refused.
func (m *Manager) parse(token string) (*claims, error) {
	cl := &claims{}
	_, err := jwt.ParseWithClaims(token, cl, func(*jwt.Token) (any, error) { return m.key, nil },
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(leeway),
		jwt.WithTimeFunc(m.now),
	)
	if err != nil {
		return nil, err
	}
	if cl.ID == "" || cl.Subject == "" {
		return nil, errors.New("token without jti or sub")
	}
	return cl, nil
}

// CookieName is the session cookie's name for r.
func (m *Manager) CookieName(r *http.Request) string {
	if m.secure(r) {
		return secureCookieName
	}
	return cookieName
}

// currentLocked returns the verified claims of the request's token and the
// key of its live session row.
func (m *Manager) currentLocked(c *gin.Context) (*claims, string, bool) {
	raw, err := c.Cookie(m.CookieName(c.Request))
	if err != nil || raw == "" {
		return nil, "", false
	}
	cl, err := m.parse(raw)
	if err != nil {
		return nil, "", false
	}
	k := hashJTI(cl.ID)
	m.refreshLocked()
	s, ok := m.sess[k]
	if !ok {
		m.loadLocked() // issued by another process within one mtime tick
		s, ok = m.sess[k]
	}
	if !ok || s.User != cl.Subject || !m.now().Before(s.Expires) {
		return nil, "", false
	}
	return cl, k, true
}

// User reports the signed-in user of the request, without renewing or
// touching the session.
func (m *Manager) User(c *gin.Context) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cl, _, ok := m.currentLocked(c)
	if !ok {
		return "", false
	}
	return cl.Subject, true
}

// SetCookie sets the session cookie. A remembered session's cookie carries
// Max-Age so it outlives the browser; otherwise it is a session cookie.
func (m *Manager) SetCookie(c *gin.Context, token string, exp time.Time, remember bool) {
	ck := &http.Cookie{
		Name:     m.CookieName(c.Request),
		Value:    token,
		Path:     "/",
		Secure:   m.secure(c.Request),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
	if remember {
		// Ceil: exp is whole seconds, so the cookie never dies before the token.
		ck.MaxAge = int((exp.Sub(m.now()) + time.Second - 1) / time.Second)
		if ck.MaxAge <= 0 {
			ck.MaxAge = -1
		}
	}
	http.SetCookie(c.Writer, ck)
}

// ClearCookie expires the session cookie and keeps the response out of caches.
func (m *Manager) ClearCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     m.CookieName(c.Request),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   m.secure(c.Request),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	c.Header("Cache-Control", "no-store")
}

// Logout revokes the caller's session (persisted, so it stays revoked across
// restarts and in every process) and expires the cookie. It succeeds even
// without a valid cookie, so the client can always finish signing out.
func (m *Manager) Logout(c *gin.Context) {
	m.mu.Lock()
	if _, k, ok := m.currentLocked(c); ok {
		m.loadLocked()
		m.deleteLocked(k)
		m.saveLocked()
	}
	m.mu.Unlock()
	m.ClearCookie(c)
}

// RevokeAll signs every session out ("sign out everywhere").
func (m *Manager) RevokeAll() {
	m.mu.Lock()
	m.sess = map[string]session{}
	m.saveLocked()
	m.mu.Unlock()
}

// RevokeUser ends every session of one account, sparing the request's own
// when c is given (its user just changed their own password).
func (m *Manager) RevokeUser(user string, c *gin.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	spare := ""
	if c != nil {
		_, spare, _ = m.currentLocked(c)
	}
	for k, s := range m.sess {
		if s.User == user && k != spare {
			delete(m.sess, k)
		}
	}
	m.saveLocked()
}

// SessionsFor lists the live sessions, newest first, marking the request's own.
func (m *Manager) SessionsFor(c *gin.Context) []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, cur, _ := m.currentLocked(c)
	m.loadLocked()
	m.pruneLocked()
	out := make([]SessionInfo, 0, len(m.sess))
	for k, s := range m.sess {
		if s.Next != "" {
			continue
		}
		out = append(out, SessionInfo{ID: k[:12], User: s.User, Created: s.Created, LastSeen: s.LastSeen,
			Expires: s.Expires, Remember: s.Remember, UA: s.UA, Current: k == cur})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// Revoke ends the session whose ID (from SessionsFor) is id. An id that
// matches no row, or more than one, revokes nothing.
func (m *Manager) Revoke(id string) bool {
	if len(id) != 12 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	match := ""
	for k, s := range m.sess {
		if s.Next == "" && strings.HasPrefix(k, id) {
			if match != "" {
				return false
			}
			match = k
		}
	}
	if match == "" {
		return false
	}
	m.deleteLocked(match)
	m.saveLocked()
	return true
}

// deleteLocked removes row k and the renewed rows still pointing at it, so a
// revoked session leaves no grace window behind.
func (m *Manager) deleteLocked(k string) {
	delete(m.sess, k)
	for o, s := range m.sess {
		if s.Next == k {
			delete(m.sess, o)
		}
	}
}

// Middleware gates a route: a valid token with a live session row passes and
// sets "user"; anything else is 401 with the cookie cleared. A token past
// half its lifetime is replaced (new jti; the old row lives out renewGrace,
// then dies), so an active user stays signed in while old copies of the
// token stop working.
func (m *Manager) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if m.skip {
			c.Set("user", "dev")
			c.Next()
			return
		}
		user, ok := m.authenticate(c)
		if !ok {
			m.ClearCookie(c)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Set("user", user)
		c.Set(aliveKey, m.alive(c))
		c.Next()
	}
}

const aliveKey = "sessionAlive"

// Alive tells, whenever it is asked, whether the session a request came with
// still stands: what outlives its request (a terminal) ends with it.
func Alive(c *gin.Context) func() bool {
	if v, ok := c.Get(aliveKey); ok {
		return v.(func() bool)
	}
	return func() bool { return true } // no session gate here (SKIP_AUTH)
}

func (m *Manager) alive(c *gin.Context) func() bool {
	m.mu.Lock()
	_, k, _ := m.currentLocked(c)
	m.mu.Unlock()
	return func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.refreshLocked()
		// A renewed session goes on under its next token.
		for m.sess[k].Next != "" {
			k = m.sess[k].Next
		}
		s, ok := m.sess[k]
		return ok && m.now().Before(s.Expires)
	}
}

func (m *Manager) authenticate(c *gin.Context) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cl, k, ok := m.currentLocked(c)
	if !ok {
		return "", false
	}
	now := m.now()
	s := m.sess[k]
	if s.Next == "" && s.Expires.Sub(now) < ttlFor(s.Remember)/2 {
		m.loadLocked()
		m.pruneLocked()
		tok, exp, next := m.issueLocked(cl.Subject, s.Remember, s.UA, now)
		if old, ok := m.sess[k]; ok {
			old.Next = next
			if g := now.Add(renewGrace); g.Before(old.Expires) {
				old.Expires = g
			}
			m.sess[k] = old
		}
		m.saveLocked()
		m.SetCookie(c, tok, exp, s.Remember)
		return cl.Subject, true
	}
	if now.Sub(s.LastSeen) >= lastSeenEvery {
		m.loadLocked()
		if s, ok := m.sess[k]; ok {
			s.LastSeen = now
			m.sess[k] = s
			m.saveLocked()
		}
	}
	return cl.Subject, true
}

// refreshLocked reloads the table when its file changed since this process
// last read or wrote it.
func (m *Manager) refreshLocked() {
	if m.dir == "" {
		return
	}
	st, err := os.Stat(filepath.Join(m.dir, sessionsFile))
	if err != nil {
		return
	}
	if !st.ModTime().Equal(m.fileMod) || st.Size() != m.fileLen {
		m.loadLocked()
	}
}

// loadLocked takes the session table on disk as the current one. Every
// Cortex process on a host shares it, so each change starts from it (and
// never writes back a table missing another process's sessions).
func (m *Manager) loadLocked() {
	if m.dir == "" {
		return
	}
	path := filepath.Join(m.dir, sessionsFile)
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	m.fileMod, m.fileLen = st.ModTime(), st.Size()
	sess := map[string]session{}
	if err := json.Unmarshal(b, &sess); err != nil {
		// A corrupt table signs everyone out; it never blocks startup.
		log.Printf("auth: unreadable session table, starting empty: %v", err)
		m.sess = map[string]session{}
		return
	}
	m.sess = sess
}

// pruneLocked drops expired rows, and rows without a user (left by the
// pre-JWT cookie scheme; no token can match them), and reports whether any
// were dropped.
func (m *Manager) pruneLocked() bool {
	now, dropped := m.now(), false
	for k, s := range m.sess {
		if s.User == "" || !now.Before(s.Expires) {
			delete(m.sess, k)
			dropped = true
		}
	}
	return dropped
}

// saveLocked writes the session table. A failed write only costs persistence
// (sessions die on the next restart); the in-memory table stays authoritative.
func (m *Manager) saveLocked() {
	if m.dir == "" {
		return
	}
	path := filepath.Join(m.dir, sessionsFile)
	b, err := json.Marshal(m.sess)
	if err == nil {
		err = writeFileAtomic(path, b)
	}
	if err != nil {
		log.Printf("auth: save sessions: %v", err)
		return
	}
	if st, err := os.Stat(path); err == nil {
		m.fileMod, m.fileLen = st.ModTime(), st.Size()
	}
}

func writeFileAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
