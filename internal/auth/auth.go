package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"tuxa.ge/finance/internal/store"
)

const (
	SessionTTL     = 30 * 24 * time.Hour
	AppSessionTTL  = 12 * time.Hour
	maxFails       = 5                // per client IP …
	lockoutFor     = 15 * time.Minute // … then locked for this long
	globalMaxFails = 20               // across all IPs within lockoutFor
	totpPeriod     = 30
	recoveryCodes  = 10
)

// Settings keys.
const (
	keyPasswordHash = "auth_password_hash"
	keyTOTPSecret   = "auth_totp_secret"
	keyTOTPLastStep = "auth_totp_last_step"
	keyRecovery     = "auth_recovery_hashes"
)

var (
	ErrLocked            = errors.New("too many failed attempts: try again in 15 minutes")
	ErrBadCredentials    = errors.New("wrong password or code")
	ErrAlreadyConfigured = errors.New("login is already set up")
	ErrBadSetupToken     = errors.New("invalid or expired setup link: use the one printed when the server started")
)

var totpOpts = totp.ValidateOpts{Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}

// Manager checks credentials and sessions. Failed-attempt counters live in
// memory, so a restart clears them.
type Manager struct {
	DB     *store.DB
	Issuer string
	Now    func() time.Time

	mu          sync.Mutex
	fails       map[string]*failure
	globalFails []time.Time
	setupToken  string
	pending     *otp.Key
}

type failure struct {
	times       []time.Time
	lockedUntil time.Time
}

func New(db *store.DB) *Manager {
	return &Manager{DB: db, Issuer: "Finance", Now: time.Now, fails: map[string]*failure{}, setupToken: randomToken(18)}
}

// Configured reports whether a password and TOTP secret exist.
func (m *Manager) Configured(ctx context.Context) (bool, error) {
	h, err := store.Setting(ctx, m.DB, keyPasswordHash)
	return h != "", err
}

// SetupToken is the one-time secret that guards the first-run setup page, so
// nobody who finds a fresh server first can claim it. Print it at startup.
func (m *Manager) SetupToken() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.setupToken
}

func (m *Manager) checkSetupToken(token string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.setupToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(m.setupToken)) == 1
}

// SetupInfo is shown on the setup page.
type SetupInfo struct {
	Secret    string // for typing into the app by hand
	QRDataURI string // data:image/png;base64,…
}

// BeginSetup creates (once) the TOTP secret to scan.
func (m *Manager) BeginSetup(ctx context.Context, token string) (SetupInfo, error) {
	if ok, err := m.Configured(ctx); err != nil || ok {
		if err == nil {
			err = ErrAlreadyConfigured
		}
		return SetupInfo{}, err
	}
	if !m.checkSetupToken(token) {
		return SetupInfo{}, ErrBadSetupToken
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil {
		key, err := totp.Generate(totp.GenerateOpts{Issuer: m.Issuer, AccountName: "dashboard", Period: totpPeriod})
		if err != nil {
			return SetupInfo{}, err
		}
		m.pending = key
	}
	img, err := m.pending.Image(220, 220)
	if err != nil {
		return SetupInfo{}, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return SetupInfo{}, err
	}
	return SetupInfo{Secret: m.pending.Secret(), QRDataURI: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

// CompleteSetup stores the password and the confirmed TOTP secret and returns
// the recovery codes (shown once).
func (m *Manager) CompleteSetup(ctx context.Context, token, password, code string) ([]string, error) {
	if ok, err := m.Configured(ctx); err != nil || ok {
		if err == nil {
			err = ErrAlreadyConfigured
		}
		return nil, err
	}
	if !m.checkSetupToken(token) {
		return nil, ErrBadSetupToken
	}
	if len([]rune(password)) < MinPasswordLen {
		return nil, fmt.Errorf("the password needs at least %d characters", MinPasswordLen)
	}
	m.mu.Lock()
	key := m.pending
	m.mu.Unlock()
	if key == nil {
		return nil, errors.New("reload the setup page and scan the code again")
	}
	step, ok := matchTOTP(key.Secret(), code, m.Now())
	if !ok {
		return nil, errors.New("that code doesn't match: check the phone's clock and try the newest code")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	codes, hashes := newRecoveryCodes()
	err = m.DB.InTx(ctx, func(tx *sql.Tx) error {
		for k, v := range map[string]string{
			keyPasswordHash: hash, keyTOTPSecret: key.Secret(), keyTOTPLastStep: strconv.FormatInt(step, 10), keyRecovery: hashes,
		} {
			if err := store.SetSetting(ctx, tx, k, v); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.pending, m.setupToken = nil, ""
	m.mu.Unlock()
	return codes, nil
}

// Login verifies the password plus a TOTP code (or a recovery code) and
// returns a new session token for the cookie.
func (m *Manager) Login(ctx context.Context, ip, userAgent, password, code string) (string, error) {
	if m.locked(ip) {
		return "", ErrLocked
	}
	ok, err := m.verify(ctx, password, code)
	if err != nil {
		return "", err
	}
	if !ok {
		m.recordFailure(ip)
		return "", ErrBadCredentials
	}
	m.mu.Lock()
	delete(m.fails, ip)
	m.mu.Unlock()
	return m.newSession(ctx, 0, ip, userAgent, SessionTTL)
}

func (m *Manager) verify(ctx context.Context, password, code string) (bool, error) {
	hash, err := store.Setting(ctx, m.DB, keyPasswordHash)
	if err != nil || hash == "" {
		return false, err
	}
	// Always run the slow hash, so timing doesn't reveal whether the code was right.
	pwOK, err := VerifyPassword(password, hash)
	if err != nil {
		return false, err
	}
	code = strings.TrimSpace(code)
	if isDigits(code) && len(code) == 6 {
		secret, err := store.Setting(ctx, m.DB, keyTOTPSecret)
		if err != nil {
			return false, err
		}
		step, ok := matchTOTP(secret, code, m.Now())
		if !ok || !pwOK {
			return false, nil
		}
		last, _ := store.Setting(ctx, m.DB, keyTOTPLastStep)
		if n, _ := strconv.ParseInt(last, 10, 64); step <= n {
			return false, nil // a code can be used once
		}
		return true, store.SetSetting(ctx, m.DB, keyTOTPLastStep, strconv.FormatInt(step, 10))
	}
	if !pwOK {
		return false, nil
	}
	return m.useRecoveryCode(ctx, code)
}

// matchTOTP accepts the current code and its neighbours (±30 s clock drift)
// and returns the time step that matched.
func matchTOTP(secret, code string, now time.Time) (int64, bool) {
	for _, d := range []int64{0, -1, 1} {
		at := now.Add(time.Duration(d*totpPeriod) * time.Second)
		want, err := totp.GenerateCodeCustom(secret, at, totpOpts)
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return at.Unix() / totpPeriod, true
		}
	}
	return 0, false
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

const recoveryAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O, 1/I

func newRecoveryCodes() ([]string, string) {
	codes := make([]string, recoveryCodes)
	hashes := make([]string, recoveryCodes)
	for i := range codes {
		b := make([]byte, 10)
		rand.Read(b)
		var sb strings.Builder
		for j, c := range b {
			if j == 5 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(c)%len(recoveryAlphabet)])
		}
		codes[i] = sb.String()
		hashes[i] = hashRecovery(codes[i])
	}
	data, _ := json.Marshal(hashes)
	return codes, string(data)
}

func normalizeRecovery(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
}

func hashRecovery(code string) string {
	sum := sha256.Sum256([]byte(normalizeRecovery(code)))
	return hex.EncodeToString(sum[:])
}

func (m *Manager) useRecoveryCode(ctx context.Context, code string) (bool, error) {
	if len(normalizeRecovery(code)) != 10 {
		return false, nil
	}
	used := false
	err := m.DB.InTx(ctx, func(tx *sql.Tx) error {
		raw, err := store.Setting(ctx, tx, keyRecovery)
		if err != nil {
			return err
		}
		var hashes []string
		json.Unmarshal([]byte(raw), &hashes)
		h := hashRecovery(code)
		for i, x := range hashes {
			if subtle.ConstantTimeCompare([]byte(x), []byte(h)) == 1 {
				hashes = append(hashes[:i], hashes[i+1:]...)
				used = true
				data, _ := json.Marshal(hashes)
				return store.SetSetting(ctx, tx, keyRecovery, string(data))
			}
		}
		return nil
	})
	return used, err
}

// RecoveryCodesLeft counts unused recovery codes.
func (m *Manager) RecoveryCodesLeft(ctx context.Context) int {
	raw, _ := store.Setting(ctx, m.DB, keyRecovery)
	var hashes []string
	json.Unmarshal([]byte(raw), &hashes)
	return len(hashes)
}

// RegenerateRecoveryCodes replaces all recovery codes.
func (m *Manager) RegenerateRecoveryCodes(ctx context.Context) ([]string, error) {
	codes, hashes := newRecoveryCodes()
	return codes, store.SetSetting(ctx, m.DB, keyRecovery, hashes)
}

func (m *Manager) locked(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	if f := m.fails[ip]; f != nil && now.Before(f.lockedUntil) {
		return true
	}
	recent := 0
	for _, t := range m.globalFails {
		if now.Sub(t) < lockoutFor {
			recent++
		}
	}
	return recent >= globalMaxFails
}

func (m *Manager) recordFailure(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	f := m.fails[ip]
	if f == nil {
		f = &failure{}
		m.fails[ip] = f
	}
	kept := f.times[:0]
	for _, t := range f.times {
		if now.Sub(t) < lockoutFor {
			kept = append(kept, t)
		}
	}
	f.times = append(kept, now)
	if len(f.times) >= maxFails {
		f.lockedUntil = now.Add(lockoutFor)
		f.times = nil
	}
	g := m.globalFails[:0]
	for _, t := range m.globalFails {
		if now.Sub(t) < lockoutFor {
			g = append(g, t)
		}
	}
	m.globalFails = append(g, now)
}

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// AppSession opens a session for the phone app after its fingerprint login
// (the phone is the second factor there). It's shorter than a browser's, and
// ends when the phone is removed on the Devices page.
func (m *Manager) AppSession(ctx context.Context, deviceID int64, ip, userAgent string) (string, error) {
	return m.newSession(ctx, deviceID, ip, userAgent, AppSessionTTL)
}

// newSession stores a session; deviceID is 0 for a browser's.
func (m *Manager) newSession(ctx context.Context, deviceID int64, ip, userAgent string, ttl time.Duration) (string, error) {
	token := randomToken(32)
	now := m.Now()
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO sessions (token_hash, created_at, expires_at, last_seen, ip, user_agent, device_id)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, 0))`, hashToken(token), store.FormatTime(now), store.FormatTime(now.Add(ttl)),
		store.FormatTime(now), ip, userAgent, deviceID)
	if err != nil {
		return "", err
	}
	m.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, store.FormatTime(now))
	return token, nil
}

// Check reports whether a session token is valid. A phone's session isn't
// once the phone was removed, even one opened while it was being removed.
func (m *Manager) Check(ctx context.Context, token string) bool {
	if token == "" {
		return false
	}
	var expires, lastSeen string
	err := m.DB.QueryRowContext(ctx, `SELECT s.expires_at, s.last_seen FROM sessions s
		LEFT JOIN devices d ON d.id = s.device_id
		WHERE s.token_hash = ? AND d.revoked_at IS NULL`, hashToken(token)).
		Scan(&expires, &lastSeen)
	if err != nil {
		return false
	}
	now := m.Now()
	exp, err := store.ParseTime(expires)
	if err != nil || !now.Before(exp) {
		return false
	}
	if seen, err := store.ParseTime(lastSeen); err == nil && now.Sub(seen) > 5*time.Minute {
		m.DB.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE token_hash = ?`, store.FormatTime(now), hashToken(token))
	}
	return true
}

// Logout ends one session.
func (m *Manager) Logout(ctx context.Context, token string) error {
	_, err := m.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// LogoutAll ends every session.
func (m *Manager) LogoutAll(ctx context.Context) (int64, error) {
	res, err := m.DB.ExecContext(ctx, `DELETE FROM sessions`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Reset removes the password, TOTP secret, recovery codes and all sessions,
// so the next server start offers first-run setup again (CLI only).
func Reset(ctx context.Context, db *store.DB) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key IN (?, ?, ?, ?)`,
			keyPasswordHash, keyTOTPSecret, keyTOTPLastStep, keyRecovery); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions`)
		return err
	})
}
