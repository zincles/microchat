package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAuthOpenRequiresRootInNonemptyCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "microchat.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.db.Exec("DELETE FROM auth_users WHERE id = ?", RootUserID); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("open empty auth catalog: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	ctx := t.Context()
	if id, hash, err := reopened.LoginCredentials(ctx, "root"); err != nil || id != RootUserID || hash != "" {
		t.Fatalf("bootstrapped credentials = %q, %q, %v", id, hash, err)
	}
	if err := reopened.SetOwnerPassword(ctx, "root record"); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.CreateUser(ctx, "guest", "guest record"); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.db.Exec("DELETE FROM auth_users WHERE id = ?", RootUserID); err != nil {
		t.Fatal(err)
	}
	if malformed, err := Open(path); err == nil {
		_ = malformed.Close()
		t.Fatal("opened nonempty auth catalog with no root")
	}
}

func TestAuthBootstrapAndModeTransition(t *testing.T) {
	st := openTemp(t)
	ctx := t.Context()
	now := time.Now()
	expires := now.Add(time.Hour)
	rootToken := [32]byte{1}
	guestToken := [32]byte{2}
	single := AuthState{RootPasswordConfigured: true}
	multi := AuthState{RootPasswordConfigured: true, MultiUser: true}

	requireAuthAccess(t, st, nil, now, AuthState{}, "", "")
	if id, hash, err := st.LoginCredentials(ctx, "root"); err != nil || id != RootUserID || hash != "" {
		t.Fatalf("fresh root credentials = %q, %q, %v", id, hash, err)
	}
	requireAuthSession(t, st, RootUserID, "", false, rootToken, now, expires, false)
	if _, err := st.CreateUser(ctx, "Guest-1", "guest record"); !errors.Is(err, ErrRootPasswordRequired) {
		t.Fatalf("create guest before setting root password = %v", err)
	}
	if err := st.SetOwnerPassword(ctx, "root record"); err != nil {
		t.Fatal(err)
	}
	requireAuthAccess(t, st, nil, now, single, "", "")
	requireAuthSession(t, st, RootUserID, "root record", true, rootToken, now, expires, false)
	requireAuthSession(t, st, RootUserID, "root record", false, rootToken, now, expires, true)

	guestID, err := st.CreateUser(ctx, "Guest-1", "guest record")
	if err != nil {
		t.Fatal(err)
	}
	if id, err := uuid.Parse(guestID); err != nil || id.Version() != 7 {
		t.Fatalf("guest ID = %q, want UUIDv7", guestID)
	}
	for _, name := range []string{"guest-1", "ROOT"} {
		if _, err := st.CreateUser(ctx, name, "duplicate record"); !errors.Is(err, ErrUsernameTaken) {
			t.Fatalf("create duplicate username %q = %v", name, err)
		}
	}
	for _, name := range []string{"", "bad name", "élise", "guest\x00", strings.Repeat("a", 65)} {
		if _, err := st.CreateUser(ctx, name, "invalid username record"); !errors.Is(err, ErrInvalidUsername) {
			t.Fatalf("create invalid username %q = %v", name, err)
		}
	}
	if _, err := st.CreateUser(ctx, "valid", ""); err == nil {
		t.Fatal("created guest with empty password hash")
	}
	if err := st.SetOwnerPassword(ctx, ""); err == nil {
		t.Fatal("cleared root password")
	}
	if id, hash, err := st.LoginCredentials(ctx, "missing"); err != nil || id != "" || hash != "root record" {
		t.Fatalf("unknown credentials = %q, %q, %v", id, hash, err)
	}
	if id, hash, err := st.LoginCredentials(ctx, "GUEST-1"); err != nil || id != guestID || hash != "guest record" {
		t.Fatalf("case-insensitive credentials = %q, %q, %v", id, hash, err)
	}
	requireAuthSession(t, st, RootUserID, "root record", false, guestToken, now, expires, false)
	requireAuthSession(t, st, guestID, "root record", true, guestToken, now, expires, false)
	requireAuthSession(t, st, guestID, "guest record", true, guestToken, now, expires, true)
	requireAuthAccess(t, st, rootToken[:], now, multi, RootUserID, "root")
	requireAuthAccess(t, st, guestToken[:], now, multi, guestID, "Guest-1")
}

func TestAuthRootPasswordRotationAcrossStores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "microchat.db")
	login, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = login.Close() })
	recovery, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recovery.Close() })

	ctx := t.Context()
	now := time.Now()
	expires := now.Add(time.Hour)
	multi := AuthState{RootPasswordConfigured: true, MultiUser: true}
	rootToken, racingToken, guestToken := [32]byte{1}, [32]byte{2}, [32]byte{3}
	const oldRecord, newRecord, guestRecord = "first record", "replacement record", "guest record"
	if err := recovery.SetOwnerPassword(ctx, oldRecord); err != nil {
		t.Fatal(err)
	}
	guestID, err := recovery.CreateUser(ctx, "guest", guestRecord)
	if err != nil {
		t.Fatal(err)
	}
	rootID, verifiedRecord, err := login.LoginCredentials(ctx, "root")
	if err != nil || rootID != RootUserID || verifiedRecord != oldRecord {
		t.Fatalf("root credentials before rotation = %q, %q, %v", rootID, verifiedRecord, err)
	}
	requireAuthSession(t, login, rootID, oldRecord, true, rootToken, now, expires, true)
	requireAuthSession(t, login, guestID, guestRecord, true, guestToken, now, expires, true)

	start := make(chan struct{})
	rotated, issued := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		rotated <- recovery.SetOwnerPassword(ctx, newRecord)
	}()
	go func() {
		<-start
		_, err := login.CreateUserSession(ctx, rootID, verifiedRecord, true, racingToken, now, expires)
		issued <- err
	}()
	close(start)
	if err := <-rotated; err != nil {
		t.Fatal(err)
	}
	if err := <-issued; err != nil {
		t.Fatal(err)
	}
	requireAuthAccess(t, login, rootToken[:], now, multi, "", "")
	requireAuthAccess(t, login, racingToken[:], now, multi, "", "")
	requireAuthAccess(t, login, guestToken[:], now, multi, guestID, "guest")
	requireAuthSession(t, login, rootID, oldRecord, true, racingToken, now, expires, false)
	requireAuthSession(t, login, rootID, newRecord, true, racingToken, now, expires, true)
}

func TestAuthSessionExpiryAndRevocation(t *testing.T) {
	st := openTemp(t)
	ctx := t.Context()
	const record = "password record"
	if err := st.SetOwnerPassword(ctx, record); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	expires := now.Add(time.Minute)
	single := AuthState{RootPasswordConfigured: true}
	expiringToken, firstToken, secondToken := [32]byte{1}, [32]byte{2}, [32]byte{3}
	requireAuthSession(t, st, RootUserID, record, false, expiringToken, now, expires, true)
	requireAuthAccess(t, st, expiringToken[:], expires.Add(-time.Nanosecond), single, RootUserID, "root")
	requireAuthAccess(t, st, expiringToken[:], expires, single, "", "")
	requireAuthSession(t, st, RootUserID, record, false, firstToken, expires, expires.Add(time.Hour), true)
	requireAuthSession(t, st, RootUserID, record, false, secondToken, expires, expires.Add(time.Hour), true)
	// Looking up the token at its original issuance time proves expiry cleanup removed the row.
	requireAuthAccess(t, st, expiringToken[:], now, single, "", "")
	if err := st.RevokeUserSession(ctx, firstToken); err != nil {
		t.Fatal(err)
	}
	requireAuthAccess(t, st, firstToken[:], expires, single, "", "")
	requireAuthAccess(t, st, secondToken[:], expires, single, RootUserID, "root")
}

func TestAuthMigratesOwnerCredentialsAndSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "microchat.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range all[:6] {
		if _, err := db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 6"); err != nil {
		t.Fatal(err)
	}
	const record = "legacy owner password record"
	if _, err := db.Exec("INSERT INTO owner_credentials (id, password_hash) VALUES (1, ?)", record); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	valid, expired := [32]byte{0xFE, 0, 0xBA}, [32]byte{0xCD}
	expires := now.Add(time.Minute)
	if _, err := db.Exec("INSERT INTO owner_sessions VALUES (?, ?), (?, ?)", valid[:], expires.UnixNano(), expired[:], now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if version, err := st.UserVersion(); err != nil || version != len(all) {
		t.Fatalf("migration version = %d, want %d: %v", version, len(all), err)
	}
	if id, hash, err := st.LoginCredentials(t.Context(), "root"); err != nil || id != RootUserID || hash != record {
		t.Fatalf("migrated root credentials = %q, %q, %v", id, hash, err)
	}
	single := AuthState{RootPasswordConfigured: true}
	requireAuthAccess(t, st, valid[:], expires.Add(-time.Nanosecond), single, RootUserID, "root")
	requireAuthAccess(t, st, valid[:], expires, single, "", "")
	requireAuthAccess(t, st, expired[:], now.Add(-time.Nanosecond), single, RootUserID, "root")
	requireAuthAccess(t, st, expired[:], now, single, "", "")
}

func requireAuthAccess(t *testing.T, st *Store, token []byte, now time.Time, wantState AuthState, wantID, wantUsername string) {
	t.Helper()
	state, id, username, err := st.AuthAccess(t.Context(), token, now)
	if err != nil || state != wantState || id != wantID || username != wantUsername {
		t.Fatalf("AuthAccess = %+v, %q, %q, %v; want %+v, %q, %q", state, id, username, err, wantState, wantID, wantUsername)
	}
}

func requireAuthSession(t *testing.T, st *Store, id, hash string, multi bool, token [32]byte, now, expires time.Time, want bool) {
	t.Helper()
	ok, err := st.CreateUserSession(t.Context(), id, hash, multi, token, now, expires)
	if err != nil || ok != want {
		t.Fatalf("CreateUserSession for %q (multi=%t) = %t, %v; want %t", id, multi, ok, err, want)
	}
}
