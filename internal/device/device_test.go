package device

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

// phone is a test stand-in for the app's two keystore keys.
type phone struct {
	upload, login *ecdsa.PrivateKey
	id            int64
}

func newPhone(t *testing.T) *phone {
	t.Helper()
	up, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	login, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return &phone{upload: up, login: login}
}

func pubB64(t *testing.T, k *ecdsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

func sign(k *ecdsa.PrivateKey, text string) string {
	sum := sha256.Sum256([]byte(text))
	sig, _ := ecdsa.SignASN1(rand.Reader, k, sum[:])
	return base64.StdEncoding.EncodeToString(sig)
}

var nonceN int

func (p *phone) request(t *testing.T, path, body string, at time.Time) *signedRequest {
	t.Helper()
	nonceN++
	nonce := "nonce-" + strconv.Itoa(nonceN) + "-abcdefghijkl"
	ts := strconv.FormatInt(at.UnixMilli(), 10)
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set(HeaderDevice, strconv.FormatInt(p.id, 10))
	r.Header.Set(HeaderTimestamp, ts)
	r.Header.Set(HeaderNonce, nonce)
	r.Header.Set(HeaderSignature, sign(p.upload, Canonical("POST", path, ts, nonce, []byte(body))))
	return &signedRequest{r, []byte(body)}
}

type signedRequest struct {
	httpRequest *http.Request
	body        []byte
}

func setup(t *testing.T) (*Registry, *time.Time) {
	t.Helper()
	db, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, store.Tbilisi)
	g := New(db)
	g.Now = func() time.Time { return now }
	return g, &now
}

func pair(t *testing.T, g *Registry) *phone {
	t.Helper()
	ctx := context.Background()
	code, _, err := g.NewPairingCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := newPhone(t)
	d, err := g.Pair(ctx, strings.ToLower(FormatCode(code)), "Nothing Phone (2)", pubB64(t, p.upload), pubB64(t, p.login))
	if err != nil {
		t.Fatal(err)
	}
	p.id = d.ID
	return p
}

func TestCanonicalMatchesTheApp(t *testing.T) {
	// The same vector is in the app's SignerTest.kt.
	got := Canonical("post", "/ingest/batch", "1760950800000", "0123456789abcdef", []byte(`{"events":[]}`))
	want := "FINANCE-V1\nPOST\n/ingest/batch\n1760950800000\n0123456789abcdef\n24de1c4a19c43ad41b013f13dcd858c17b0daa7f33a53f19913e5b11366d1c2e"
	if got != want {
		t.Errorf("canonical =\n%s\nwant\n%s", got, want)
	}
	if LoginText(7, "abc") != "FINANCE-LOGIN-V1\n7\nabc" {
		t.Errorf("login text = %q", LoginText(7, "abc"))
	}
}

func TestPairing(t *testing.T) {
	ctx := context.Background()
	g, now := setup(t)
	code, exp, err := g.NewPairingCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 10 || !exp.Equal(now.Add(PairingTTL)) {
		t.Fatalf("code %q expires %v", code, exp)
	}
	p := newPhone(t)
	if _, err := g.Pair(ctx, code, "x", "not a key", pubB64(t, p.login)); !errors.Is(err, ErrBadKey) {
		t.Errorf("bad key: %v", err)
	}
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if _, err := g.Pair(ctx, code, "x", pubB64(t, p384), pubB64(t, p.login)); !errors.Is(err, ErrBadKey) {
		t.Errorf("P-384 key: %v", err)
	}
	d, err := g.Pair(ctx, code, "  ", pubB64(t, p.upload), pubB64(t, p.login))
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Phone" || d.ID == 0 {
		t.Errorf("device = %+v", d)
	}
	if _, err := g.Pair(ctx, code, "again", pubB64(t, p.upload), pubB64(t, p.login)); !errors.Is(err, ErrBadCode) {
		t.Errorf("used code: %v", err)
	}
	old, _, _ := g.NewPairingCode(ctx)
	*now = now.Add(PairingTTL + time.Second)
	if _, err := g.Pair(ctx, old, "late", pubB64(t, p.upload), pubB64(t, p.login)); !errors.Is(err, ErrBadCode) {
		t.Errorf("expired code: %v", err)
	}
	list, err := g.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
}

func TestTooManyWrongCodes(t *testing.T) {
	ctx := context.Background()
	g, _ := setup(t)
	p := newPhone(t)
	for i := 0; i < maxPairFails; i++ {
		g.Pair(ctx, "WRONGCODE1", "x", pubB64(t, p.upload), pubB64(t, p.login))
	}
	code, _, _ := g.NewPairingCode(ctx)
	if _, err := g.Pair(ctx, code, "x", pubB64(t, p.upload), pubB64(t, p.login)); !errors.Is(err, ErrTooManyCodes) {
		t.Errorf("after %d wrong codes: %v", maxPairFails, err)
	}
}

func TestVerify(t *testing.T) {
	ctx := context.Background()
	g, now := setup(t)
	p := pair(t, g)
	body := `{"events":[]}`

	req := p.request(t, "/ingest/batch", body, *now)
	d, err := g.Verify(ctx, req.httpRequest, req.body)
	if err != nil || d.ID != p.id {
		t.Fatalf("verify = %+v, %v", d, err)
	}
	if _, err := g.Verify(ctx, req.httpRequest, req.body); !errors.Is(err, ErrReplay) {
		t.Errorf("replay: %v", err)
	}
	if got, _ := g.Get(ctx, p.id); got.LastSeen == "" {
		t.Error("last_seen not set")
	}

	req = p.request(t, "/ingest/batch", body, *now)
	if _, err := g.Verify(ctx, req.httpRequest, []byte(`{"events":[{}]}`)); !errors.Is(err, ErrBadRequest) {
		t.Errorf("changed body: %v", err)
	}
	req = p.request(t, "/ingest/batch", body, *now)
	req.httpRequest.URL.Path = "/api/app/cash"
	if _, err := g.Verify(ctx, req.httpRequest, req.body); !errors.Is(err, ErrBadRequest) {
		t.Errorf("other path: %v", err)
	}
	req = p.request(t, "/ingest/batch", body, now.Add(-MaxSkew-time.Second))
	if _, err := g.Verify(ctx, req.httpRequest, req.body); !errors.Is(err, ErrBadRequest) {
		t.Errorf("old timestamp: %v", err)
	}
	other := newPhone(t)
	other.id = p.id
	req = other.request(t, "/ingest/batch", body, *now)
	if _, err := g.Verify(ctx, req.httpRequest, req.body); !errors.Is(err, ErrBadRequest) {
		t.Errorf("someone else's key: %v", err)
	}
	unsigned := httptest.NewRequest("POST", "/ingest/batch", nil)
	if _, err := g.Verify(ctx, unsigned, nil); !errors.Is(err, ErrUnsigned) {
		t.Errorf("unsigned: %v", err)
	}

	if err := g.Revoke(ctx, p.id); err != nil {
		t.Fatal(err)
	}
	req = p.request(t, "/ingest/batch", body, *now)
	if _, err := g.Verify(ctx, req.httpRequest, req.body); !errors.Is(err, ErrRevoked) {
		t.Errorf("revoked: %v", err)
	}
}

func TestLogin(t *testing.T) {
	g, now := setup(t)
	p := pair(t, g)
	d, err := g.Get(context.Background(), p.id)
	if err != nil {
		t.Fatal(err)
	}
	c := g.NewChallenge(d.ID)
	if err := g.CheckLogin(d, c, sign(p.upload, LoginText(d.ID, c))); !errors.Is(err, ErrBadChallenge) {
		t.Errorf("signed with the upload key: %v", err)
	}
	c = g.NewChallenge(d.ID)
	if err := g.CheckLogin(d, c, sign(p.login, LoginText(d.ID, c))); err != nil {
		t.Errorf("login: %v", err)
	}
	if err := g.CheckLogin(d, c, sign(p.login, LoginText(d.ID, c))); !errors.Is(err, ErrBadChallenge) {
		t.Errorf("challenge used twice: %v", err)
	}
	c = g.NewChallenge(d.ID)
	*now = now.Add(ChallengeTTL + time.Second)
	if err := g.CheckLogin(d, c, sign(p.login, LoginText(d.ID, c))); !errors.Is(err, ErrBadChallenge) {
		t.Errorf("expired challenge: %v", err)
	}
	other := Device{ID: d.ID + 1, loginKey: d.loginKey}
	c = g.NewChallenge(d.ID)
	if err := g.CheckLogin(other, c, sign(p.login, LoginText(other.ID, c))); !errors.Is(err, ErrBadChallenge) {
		t.Errorf("another device's challenge: %v", err)
	}
}
