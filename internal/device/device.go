// Package device pairs the own Android app with the server and checks what
// it sends (PLAN.md section 10.1). A phone holds two P-256 keys in its
// hardware keystore: the upload key signs every request, the login key
// (usable only after a fingerprint) signs a one-time login challenge.
package device

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"tuxa.ge/finance/internal/store"
)

const (
	// PairingTTL is how long a QR code from the dashboard can be used.
	PairingTTL = 10 * time.Minute
	// MaxSkew is how far a request's timestamp may be from the server clock.
	MaxSkew = 5 * time.Minute
	// ChallengeTTL is how long a login challenge can be signed.
	ChallengeTTL = 2 * time.Minute

	codeLength     = 10
	codeAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O, 1/I
	maxPairFails   = 20                                 // wrong codes per pairFailWindow, from anyone
	pairFailWindow = 15 * time.Minute
)

// Headers of a signed request.
const (
	HeaderDevice    = "X-Device"
	HeaderTimestamp = "X-Timestamp" // Unix milliseconds
	HeaderNonce     = "X-Nonce"
	HeaderSignature = "X-Signature" // base64 ASN.1 ECDSA-SHA256
)

var (
	ErrBadCode      = errors.New("the pairing code is wrong, used or expired: make a new one on the Devices page")
	ErrTooManyCodes = errors.New("too many wrong pairing codes: try again in 15 minutes")
	ErrBadKey       = errors.New("not a P-256 public key")
	ErrRevoked      = errors.New("this phone was removed on the dashboard")
	ErrUnsigned     = errors.New("not a signed request")
	ErrBadRequest   = errors.New("bad signature, timestamp or nonce")
	ErrReplay       = errors.New("this request was already received")
	ErrBadChallenge = errors.New("the login challenge is wrong or expired")
)

// Device is a paired phone.
type Device struct {
	ID        int64
	Name      string
	CreatedAt string
	LastSeen  string // "" = never sent anything
	RevokedAt string // "" = active

	uploadKey *ecdsa.PublicKey
	loginKey  *ecdsa.PublicKey
}

func (d Device) Revoked() bool { return d.RevokedAt != "" }

// Registry stores devices and checks their requests. Login challenges and
// the wrong-code counter live in memory, so a restart clears them.
type Registry struct {
	DB  *store.DB
	Now func() time.Time

	mu         sync.Mutex
	challenges map[string]challenge
	pairFails  []time.Time
	seenWrites map[int64]time.Time // last_seen is written at most once a minute
}

type challenge struct {
	deviceID int64
	expires  time.Time
}

func New(db *store.DB) *Registry {
	return &Registry{DB: db, Now: time.Now}
}

func (g *Registry) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// ---------- Pairing ----------

// NewPairingCode makes a one-time code for the dashboard's QR code.
func (g *Registry) NewPairingCode(ctx context.Context) (string, time.Time, error) {
	b := make([]byte, codeLength)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)] // 256 is a multiple of 32: no bias
	}
	code := string(b)
	now := g.now()
	expires := now.Add(PairingTTL)
	if _, err := g.DB.ExecContext(ctx, `DELETE FROM pairing_codes WHERE device_id IS NULL AND expires_at < ?`,
		store.FormatTime(now)); err != nil {
		return "", time.Time{}, err
	}
	_, err := g.DB.ExecContext(ctx, `INSERT INTO pairing_codes (code_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		hashCode(code), store.FormatTime(now), store.FormatTime(expires))
	return code, expires, err
}

// FormatCode groups a code for reading: "ABCDE-FGHJK".
func FormatCode(code string) string {
	if len(code) != codeLength {
		return code
	}
	return code[:5] + "-" + code[5:]
}

func normalizeCode(code string) string {
	code = strings.ToUpper(code)
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, code)
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// Pair registers a phone with a code from the dashboard. Keys are base64
// X.509 SubjectPublicKeyInfo, which is what Android's PublicKey.getEncoded gives.
func (g *Registry) Pair(ctx context.Context, code, name, uploadKey, loginKey string) (Device, error) {
	if g.tooManyFails() {
		return Device{}, ErrTooManyCodes
	}
	up, err := ParseKey(uploadKey)
	if err != nil {
		return Device{}, fmt.Errorf("upload key: %w", err)
	}
	login, err := ParseKey(loginKey)
	if err != nil {
		return Device{}, fmt.Errorf("login key: %w", err)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Phone"
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	now := store.FormatTime(g.now())
	var d Device
	err = g.DB.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pairing_codes
			WHERE code_hash = ? AND device_id IS NULL AND expires_at >= ?`, hashCode(code), now).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return ErrBadCode
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO devices (name, upload_public_key, login_public_key, created_at)
			VALUES (?, ?, ?, ?)`, name, strings.TrimSpace(uploadKey), strings.TrimSpace(loginKey), now)
		if err != nil {
			return err
		}
		d.ID, _ = r.LastInsertId()
		_, err = tx.ExecContext(ctx, `UPDATE pairing_codes SET device_id = ? WHERE code_hash = ?`, d.ID, hashCode(code))
		return err
	})
	if errors.Is(err, ErrBadCode) {
		g.recordPairFail()
	}
	if err != nil {
		return Device{}, err
	}
	d.Name, d.CreatedAt, d.uploadKey, d.loginKey = name, now, up, login
	return d, nil
}

func (g *Registry) tooManyFails() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	cut := g.now().Add(-pairFailWindow)
	kept := g.pairFails[:0]
	for _, t := range g.pairFails {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	g.pairFails = kept
	return len(kept) >= maxPairFails
}

func (g *Registry) recordPairFail() {
	g.mu.Lock()
	g.pairFails = append(g.pairFails, g.now())
	g.mu.Unlock()
}

// ParseKey reads a base64 (standard or URL alphabet) SubjectPublicKeyInfo of
// a P-256 key.
func ParseKey(s string) (*ecdsa.PublicKey, error) {
	der, err := decodeB64(s)
	if err != nil {
		return nil, ErrBadKey
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, ErrBadKey
	}
	k, ok := pub.(*ecdsa.PublicKey)
	if !ok || k.Curve != elliptic.P256() {
		return nil, ErrBadKey
	}
	return k, nil
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not base64")
}

// ---------- Listing ----------

func (g *Registry) List(ctx context.Context) ([]Device, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT id, name, created_at, COALESCE(last_seen, ''), COALESCE(revoked_at, '')
		FROM devices ORDER BY revoked_at IS NOT NULL, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Name, &d.CreatedAt, &d.LastSeen, &d.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Get loads a device with its keys.
func (g *Registry) Get(ctx context.Context, id int64) (Device, error) {
	var d Device
	var up, login string
	err := g.DB.QueryRowContext(ctx, `SELECT id, name, created_at, COALESCE(last_seen, ''), COALESCE(revoked_at, ''),
		upload_public_key, login_public_key FROM devices WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.CreatedAt, &d.LastSeen, &d.RevokedAt, &up, &login)
	if err != nil {
		return d, err
	}
	if d.uploadKey, err = ParseKey(up); err != nil {
		return d, err
	}
	d.loginKey, err = ParseKey(login)
	return d, err
}

// Revoke stops both of a phone's keys from working.
func (g *Registry) Revoke(ctx context.Context, id int64) error {
	_, err := g.DB.ExecContext(ctx, `UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		store.FormatTime(g.now()), id)
	return err
}

// ---------- Signed requests ----------

// Canonical is the text a request signature covers. The app builds the same
// string (android/…/net/Signer.kt); keep the two in step.
func Canonical(method, path, timestamp, nonce string, body []byte) string {
	sum := sha256.Sum256(body)
	return strings.Join([]string{"FINANCE-V1", strings.ToUpper(method), path, timestamp, nonce, hex.EncodeToString(sum[:])}, "\n")
}

// LoginText is what the login key signs for a challenge.
func LoginText(deviceID int64, challenge string) string {
	return "FINANCE-LOGIN-V1\n" + strconv.FormatInt(deviceID, 10) + "\n" + challenge
}

var nonceRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// WriteRevoked tells a phone with a valid signature that it was removed on
// the dashboard, so the app can say so instead of retrying forever.
func WriteRevoked(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	json.NewEncoder(w).Encode(map[string]string{"error": "revoked", "message": ErrRevoked.Error()})
}

// Signed reports whether a request claims to come from a device.
func Signed(r *http.Request) bool { return r.Header.Get(HeaderDevice) != "" }

// Verify checks a signed request over its already-read body and returns the
// device. ErrRevoked means the signature was right but the phone was removed.
func (g *Registry) Verify(ctx context.Context, r *http.Request, body []byte) (Device, error) {
	if !Signed(r) {
		return Device{}, ErrUnsigned
	}
	id, err := strconv.ParseInt(r.Header.Get(HeaderDevice), 10, 64)
	if err != nil || id <= 0 {
		return Device{}, ErrBadRequest
	}
	ts := r.Header.Get(HeaderTimestamp)
	ms, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return Device{}, ErrBadRequest
	}
	now := g.now()
	if skew := now.Sub(time.UnixMilli(ms)); skew > MaxSkew || skew < -MaxSkew {
		return Device{}, fmt.Errorf("%w: the phone's clock is %s off", ErrBadRequest, skew.Round(time.Second))
	}
	nonce := r.Header.Get(HeaderNonce)
	if !nonceRe.MatchString(nonce) {
		return Device{}, ErrBadRequest
	}
	sig, err := decodeB64(r.Header.Get(HeaderSignature))
	if err != nil {
		return Device{}, ErrBadRequest
	}
	d, err := g.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrBadRequest
	} else if err != nil {
		return Device{}, err
	}
	digest := sha256.Sum256([]byte(Canonical(r.Method, r.URL.Path, ts, nonce, body)))
	if !ecdsa.VerifyASN1(d.uploadKey, digest[:], sig) {
		return Device{}, ErrBadRequest
	}
	if d.Revoked() {
		return d, ErrRevoked
	}
	if err := g.useNonce(ctx, d.ID, nonce, now); err != nil {
		return Device{}, err
	}
	g.touch(ctx, d.ID, now)
	return d, nil
}

func (g *Registry) useNonce(ctx context.Context, deviceID int64, nonce string, now time.Time) error {
	if _, err := g.DB.ExecContext(ctx, `DELETE FROM device_nonces WHERE expires_at < ?`, store.FormatTime(now)); err != nil {
		return err
	}
	// Kept twice the skew: a timestamp from the far edge of the window stays
	// refused for as long as it could otherwise be accepted.
	res, err := g.DB.ExecContext(ctx, `INSERT INTO device_nonces (nonce, device_id, expires_at) VALUES (?, ?, ?)
		ON CONFLICT (nonce) DO NOTHING`, nonce, deviceID, store.FormatTime(now.Add(2*MaxSkew)))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrReplay
	}
	return nil
}

func (g *Registry) touch(ctx context.Context, id int64, now time.Time) {
	g.mu.Lock()
	if g.seenWrites == nil {
		g.seenWrites = map[int64]time.Time{}
	}
	last := g.seenWrites[id]
	if now.Sub(last) < time.Minute {
		g.mu.Unlock()
		return
	}
	g.seenWrites[id] = now
	g.mu.Unlock()
	g.DB.ExecContext(ctx, `UPDATE devices SET last_seen = ? WHERE id = ?`, store.FormatTime(now), id)
}

// ---------- Fingerprint login ----------

// NewChallenge returns a one-time text for the device's login key to sign.
func (g *Registry) NewChallenge(deviceID int64) string {
	b := make([]byte, 32)
	rand.Read(b)
	c := base64.RawURLEncoding.EncodeToString(b)
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.challenges == nil {
		g.challenges = map[string]challenge{}
	}
	for k, v := range g.challenges {
		if now.After(v.expires) {
			delete(g.challenges, k)
		}
	}
	g.challenges[c] = challenge{deviceID: deviceID, expires: now.Add(ChallengeTTL)}
	return c
}

// CheckLogin verifies the login key's signature over a challenge from
// NewChallenge. A challenge works once.
func (g *Registry) CheckLogin(d Device, chal, signature string) error {
	g.mu.Lock()
	c, ok := g.challenges[chal]
	delete(g.challenges, chal)
	g.mu.Unlock()
	if !ok || c.deviceID != d.ID || g.now().After(c.expires) {
		return ErrBadChallenge
	}
	sig, err := decodeB64(signature)
	if err != nil {
		return ErrBadChallenge
	}
	digest := sha256.Sum256([]byte(LoginText(d.ID, chal)))
	if d.loginKey == nil || !ecdsa.VerifyASN1(d.loginKey, digest[:], sig) {
		return ErrBadChallenge
	}
	return nil
}
