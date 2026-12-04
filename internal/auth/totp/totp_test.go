package totp

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/db"
)

// RFC 6238 appendix B (SHA-1), last six digits.
func TestCodeRFC6238(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for _, c := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {2000000000, "279037"}} {
		got, err := Code(secret, Step(time.Unix(c.unix, 0)))
		if err != nil || got != c.want {
			t.Errorf("%d: %s %v, want %s", c.unix, got, err, c.want)
		}
	}
	if u := URI("ABC", "boss@example.com"); !strings.HasPrefix(u, "otpauth://totp/WithAlbum:boss@example.com?") || !strings.Contains(u, "secret=ABC") || !strings.Contains(u, "issuer=WithAlbum") {
		t.Fatal(u)
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users (user_id, login_name, display_name, password_hash, server_role, status)
		VALUES ('u1', 'boss@example.com', 'Boss', 'x', 'SERVER_ADMIN', 'active')`); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestStore(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := New(openDB(t), func() time.Time { return now })
	ctx := context.Background()
	if err := s.Check(ctx, "u1", ""); err != nil {
		t.Fatalf("off: %v", err)
	}
	if _, err := s.Confirm(ctx, "u1", "123456"); !errors.Is(err, ErrNoSetup) {
		t.Fatal(err)
	}
	secret, _, err := s.Start(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	code := func(d int64) string { c, _ := Code(secret, Step(now)+d); return c }
	if _, err := s.Confirm(ctx, "u1", "000000"); !errors.Is(err, ErrInvalid) && code(0) != "000000" {
		t.Fatal(err)
	}
	rec, err := s.Confirm(ctx, "u1", code(0))
	if err != nil || len(rec) != RecoveryCodes {
		t.Fatalf("%v %v", rec, err)
	}
	if st, _ := s.State(ctx, "u1"); !st.Enabled || st.RecoveryLeft != RecoveryCodes {
		t.Fatalf("%+v", st)
	}
	if _, _, err := s.Start(ctx, "u1"); !errors.Is(err, ErrEnabled) {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "u1", ""); !errors.Is(err, ErrRequired) {
		t.Fatal(err)
	}
	// The confirming code is used; the next step's is fresh, once.
	if err := s.Check(ctx, "u1", code(0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("replayed code: %v", err)
	}
	if err := s.Check(ctx, "u1", code(1)[:3]+" "+code(1)[3:]); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "u1", code(1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("replayed code: %v", err)
	}
	if err := s.Check(ctx, "u1", code(5)); !errors.Is(err, ErrInvalid) {
		t.Fatal("a far step was accepted")
	}
	// A recovery code works once, typed in lower case without the dash.
	if err := s.Check(ctx, "u1", strings.ToLower(strings.ReplaceAll(rec[0], "-", ""))); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "u1", rec[0]); !errors.Is(err, ErrInvalid) {
		t.Fatal("recovery code reused")
	}
	if st, _ := s.State(ctx, "u1"); st.RecoveryLeft != RecoveryCodes-1 {
		t.Fatalf("%+v", st)
	}
	if err := s.Disable(ctx, "", "u1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Disable(ctx, "", "u1"); !errors.Is(err, ErrDisabled) {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "u1", ""); err != nil {
		t.Fatal(err)
	}
}

func TestSetupExpiresAndLocks(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := New(openDB(t), func() time.Time { return now })
	ctx := context.Background()
	secret, _, err := s.Start(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	good, _ := Code(secret, Step(now))
	bad := "000000"
	if bad == good {
		bad = "111111"
	}
	for range SetupFailures {
		if _, err := s.Confirm(ctx, "u1", bad); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := s.Confirm(ctx, "u1", good); !errors.Is(err, ErrNoSetup) {
		t.Fatalf("after %d failures: %v", SetupFailures, err)
	}
	secret, _, _ = s.Start(ctx, "u1")
	now = now.Add(SetupTTL + time.Minute)
	good, _ = Code(secret, Step(now))
	if _, err := s.Confirm(ctx, "u1", good); !errors.Is(err, ErrNoSetup) {
		t.Fatalf("expired: %v", err)
	}
}
