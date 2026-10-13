package auth

import (
	"context"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"tuxa.ge/finance/internal/store"
)

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := VerifyPassword("correct horse battery", h); !ok {
		t.Error("right password rejected")
	}
	if ok, _ := VerifyPassword("correct horse batterY", h); ok {
		t.Error("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Error("hashes must be salted")
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(t *testing.T) (*Manager, *clock, string, []string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := &clock{time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)}
	m := New(db)
	m.Now = c.now

	if _, err := m.BeginSetup(ctx, "wrong-token"); err != ErrBadSetupToken {
		t.Fatalf("setup without the token: %v", err)
	}
	info, err := m.BeginSetup(ctx, m.SetupToken())
	if err != nil {
		t.Fatal(err)
	}
	if info.Secret == "" || len(info.QRDataURI) < 100 {
		t.Fatalf("setup info = %+v", info)
	}
	tok := m.SetupToken()
	if _, err := m.CompleteSetup(ctx, tok, "short", code(t, info.Secret, c.t)); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := m.CompleteSetup(ctx, tok, "a long enough password", "000000"); err == nil {
		t.Fatal("wrong TOTP accepted at setup")
	}
	codes, err := m.CompleteSetup(ctx, tok, "a long enough password", code(t, info.Secret, c.t))
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 10 {
		t.Fatalf("recovery codes = %d", len(codes))
	}
	if _, err := m.BeginSetup(ctx, tok); err != ErrAlreadyConfigured {
		t.Fatalf("second setup: %v", err)
	}
	return m, c, info.Secret, codes
}

func code(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := totp.GenerateCodeCustom(secret, at, totpOpts)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLoginFlow(t *testing.T) {
	ctx := context.Background()
	m, c, secret, codes := setup(t)

	c.t = c.t.Add(time.Minute)
	tok, err := m.Login(ctx, "1.2.3.4", "test", "a long enough password", code(t, secret, c.t))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Check(ctx, tok) {
		t.Fatal("fresh session invalid")
	}
	// The same TOTP code can't be used twice.
	if _, err := m.Login(ctx, "1.2.3.4", "test", "a long enough password", code(t, secret, c.t)); err != ErrBadCredentials {
		t.Fatalf("replayed code: %v", err)
	}
	// Wrong password with the right code fails.
	c.t = c.t.Add(time.Minute)
	if _, err := m.Login(ctx, "1.2.3.4", "test", "wrong password!!", code(t, secret, c.t)); err != ErrBadCredentials {
		t.Fatalf("wrong password: %v", err)
	}
	// A recovery code works once.
	if _, err := m.Login(ctx, "5.6.7.8", "test", "a long enough password", codes[0]); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if _, err := m.Login(ctx, "5.6.7.8", "test", "a long enough password", codes[0]); err != ErrBadCredentials {
		t.Fatalf("reused recovery code: %v", err)
	}
	if left := m.RecoveryCodesLeft(ctx); left != 9 {
		t.Errorf("recovery codes left = %d", left)
	}

	// Sessions expire after 30 days and can be logged out.
	c.t = c.t.Add(SessionTTL + time.Hour)
	if m.Check(ctx, tok) {
		t.Error("expired session still valid")
	}
	c.t = c.t.Add(time.Minute)
	tok2, err := m.Login(ctx, "1.2.3.4", "test", "a long enough password", code(t, secret, c.t))
	if err != nil {
		t.Fatal(err)
	}
	m.Logout(ctx, tok2)
	if m.Check(ctx, tok2) {
		t.Error("logged-out session still valid")
	}
}

func TestLockout(t *testing.T) {
	ctx := context.Background()
	m, c, secret, _ := setup(t)
	for i := 0; i < maxFails; i++ {
		if _, err := m.Login(ctx, "9.9.9.9", "x", "nope nope nope", "123456"); err != ErrBadCredentials {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	c.t = c.t.Add(time.Minute)
	if _, err := m.Login(ctx, "9.9.9.9", "x", "a long enough password", code(t, secret, c.t)); err != ErrLocked {
		t.Fatalf("locked IP got in: %v", err)
	}
	// Another IP isn't affected.
	if _, err := m.Login(ctx, "1.1.1.1", "x", "a long enough password", code(t, secret, c.t)); err != nil {
		t.Fatalf("other IP: %v", err)
	}
	c.t = c.t.Add(lockoutFor + time.Minute)
	if _, err := m.Login(ctx, "9.9.9.9", "x", "a long enough password", code(t, secret, c.t)); err != nil {
		t.Fatalf("after lockout: %v", err)
	}
}

func TestReset(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := setup(t)
	if err := Reset(ctx, m.DB); err != nil {
		t.Fatal(err)
	}
	if ok, _ := m.Configured(ctx); ok {
		t.Error("still configured after reset")
	}
}
