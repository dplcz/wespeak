package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/crypto"
)

type stubProtector struct {
	scheme string
	sealFn func([]byte) (SecretEnvelope, error)
	openFn func(SecretEnvelope) ([]byte, error)
}

func (s stubProtector) Scheme() string { return s.scheme }

func (s stubProtector) Seal(plaintext []byte) (SecretEnvelope, error) {
	if s.sealFn != nil {
		return s.sealFn(plaintext)
	}
	return PlaintextProtector{}.Seal(plaintext)
}

func (s stubProtector) Open(env SecretEnvelope) ([]byte, error) {
	if s.openFn != nil {
		return s.openFn(env)
	}
	return PlaintextProtector{}.Open(env)
}

type migrateFixture struct {
	store     *Store
	id1       IdentityProfile
	id2       IdentityProfile
	id1Export string
	id2Export string
	bm1       Bookmark
	bm2       Bookmark
	connTime  time.Time
}

func seedMigrationStore(t *testing.T) migrateFixture {
	t.Helper()
	st := openTestStore(t)
	ctx := context.Background()

	id1, err := st.Identities.Create(ctx, CreateIdentityOptions{
		Name:             "Primary",
		DefaultNickname:  "Alice",
		PhoneticNickname: "A-Lice",
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	if err != nil {
		t.Fatalf("Create id1: %v", err)
	}
	id2, err := st.Identities.Create(ctx, CreateIdentityOptions{
		Name:             "Backup",
		DefaultNickname:  "AliceAlt",
		MinSecurityLevel: 8,
	})
	if err != nil {
		t.Fatalf("Create id2: %v", err)
	}
	exp1, err := st.Identities.ExportTS3String(id1.ID)
	if err != nil {
		t.Fatalf("ExportTS3String id1: %v", err)
	}
	exp2, err := st.Identities.ExportTS3String(id2.ID)
	if err != nil {
		t.Fatalf("ExportTS3String id2: %v", err)
	}

	bm1, err := st.Bookmarks.Create(Bookmark{
		Name:             "FullSecrets",
		Host:             "voice1.example.invalid",
		Port:             9987,
		ServerPassword:   "srv-secret-alpha",
		DefaultChannel:   "/Team",
		ChannelPassword:  "ch-secret-beta",
		IdentityID:       id1.ID,
		Nickname:         "Alice",
		DefaultToken:     "tok-secret-gamma",
		AutoSubscribeAll: true,
		Notes:            "all secrets set",
	})
	if err != nil {
		t.Fatalf("Create bm1: %v", err)
	}
	connTime := time.Now().UTC().Truncate(time.Second)
	if err := st.Bookmarks.MarkServerConnected(bm1.ID, bm1.Address(), "server-uid-1234", connTime); err != nil {
		t.Fatalf("MarkServerConnected: %v", err)
	}
	bm1, err = st.Bookmarks.Get(bm1.ID)
	if err != nil {
		t.Fatalf("Get bm1: %v", err)
	}

	bm2, err := st.Bookmarks.Create(Bookmark{
		Name:           "PartialSecrets",
		Host:           "voice2.example.invalid",
		Port:           9988,
		ServerPassword: "srv-only-password",
	})
	if err != nil {
		t.Fatalf("Create bm2: %v", err)
	}

	return migrateFixture{
		store:     st,
		id1:       id1,
		id2:       id2,
		id1Export: exp1,
		id2Export: exp2,
		bm1:       bm1,
		bm2:       bm2,
		connTime:  connTime,
	}
}

func assertFixtureIntact(t *testing.T, st *Store, fx migrateFixture) {
	t.Helper()

	if err := st.VerifySecrets(); err != nil {
		t.Fatalf("VerifySecrets: %v", err)
	}

	def, err := st.Identities.GetDefault()
	if err != nil || def.ID != fx.id1.ID || def.UID != fx.id1.UID {
		t.Fatalf("default identity mismatch: %+v err=%v", def, err)
	}
	for _, tc := range []struct {
		prof   IdentityProfile
		export string
	}{
		{prof: fx.id1, export: fx.id1Export},
		{prof: fx.id2, export: fx.id2Export},
	} {
		cid, err := st.Identities.LoadCryptoIdentity(tc.prof.ID)
		if err != nil {
			t.Fatalf("LoadCryptoIdentity(%s): %v", tc.prof.Name, err)
		}
		gotExp, err := cid.ExportTS3Identity()
		if err != nil || gotExp != tc.export {
			t.Fatalf("exported key mismatch for %s: err=%v", tc.prof.Name, err)
		}
		sig, err := cid.SignProof([]byte("migrate-proof"))
		if err != nil || !crypto.VerifyProof(&cid.PrivateKey.PublicKey, []byte("migrate-proof"), sig) {
			t.Fatalf("SignProof/VerifyProof failed for %s: err=%v", tc.prof.Name, err)
		}
	}

	gotBM1, err := st.Bookmarks.Get(fx.bm1.ID)
	if err != nil {
		t.Fatalf("Get bm1: %v", err)
	}
	if gotBM1.ServerPassword != fx.bm1.ServerPassword ||
		gotBM1.ChannelPassword != fx.bm1.ChannelPassword ||
		gotBM1.DefaultToken != fx.bm1.DefaultToken ||
		gotBM1.ServerUID != "server-uid-1234" ||
		gotBM1.DefaultChannel != "/Team" ||
		gotBM1.IdentityID != fx.id1.ID ||
		gotBM1.Nickname != "Alice" ||
		!gotBM1.AutoSubscribeAll ||
		gotBM1.Notes != "all secrets set" ||
		gotBM1.LastConnectedAt == nil ||
		!gotBM1.LastConnectedAt.Equal(fx.connTime) {
		t.Fatalf("bm1 mismatch after migration: %+v", gotBM1)
	}

	gotBM2, err := st.Bookmarks.Get(fx.bm2.ID)
	if err != nil {
		t.Fatalf("Get bm2: %v", err)
	}
	if gotBM2.ServerPassword != "srv-only-password" || gotBM2.ChannelPassword != "" || gotBM2.DefaultToken != "" {
		t.Fatalf("bm2 mismatch after migration: %+v", gotBM2)
	}
}

func assertDiskEncrypted(t *testing.T, st *Store, fx migrateFixture) {
	t.Helper()
	idRaw, err := os.ReadFile(st.IdentitiesPath())
	if err != nil {
		t.Fatalf("read identities.json: %v", err)
	}
	idStr := string(idRaw)
	if !strings.Contains(idStr, SchemeAES256GCMPBKDF2V1) ||
		strings.Contains(idStr, `"`+SchemePlaintext+`"`) ||
		strings.Contains(idStr, fx.id1Export) ||
		strings.Contains(idStr, fx.id2Export) {
		t.Fatal("identities.json is not cleanly encrypted with SchemeAES256GCMPBKDF2V1")
	}

	bmRaw, err := os.ReadFile(st.BookmarksPath())
	if err != nil {
		t.Fatalf("read bookmarks.json: %v", err)
	}
	bmStr := string(bmRaw)
	if !strings.Contains(bmStr, SchemeAES256GCMPBKDF2V1) || strings.Contains(bmStr, `"`+SchemePlaintext+`"`) {
		t.Fatal("bookmarks.json is not cleanly encrypted with SchemeAES256GCMPBKDF2V1")
	}
	for _, secret := range []string{"srv-secret-alpha", "ch-secret-beta", "tok-secret-gamma", "srv-only-password"} {
		if strings.Contains(bmStr, secret) {
			t.Fatalf("bookmarks.json leaked plaintext %q", secret)
		}
	}
}

func TestStoreMigratePlaintextPassphraseCycle(t *testing.T) {
	fx := seedMigrationStore(t)
	st := fx.store
	pw1 := newFastTestPassphraseProtector(t, "passphrase-one")
	pw2 := newFastTestPassphraseProtector(t, "passphrase-two")
	pwWrong := newFastTestPassphraseProtector(t, "wrong-passphrase")

	if got := st.Protector().Scheme(); got != SchemePlaintext {
		t.Fatalf("initial Protector().Scheme() = %q, want %q", got, SchemePlaintext)
	}
	assertFixtureIntact(t, st, fx)

	// 1. Plaintext -> Passphrase1.
	if err := st.MigrateSecretProtector(pw1); err != nil {
		t.Fatalf("Migrate Plaintext -> pw1: %v", err)
	}
	if got := st.Protector().Scheme(); got != SchemeAES256GCMPBKDF2V1 {
		t.Fatalf("Protector().Scheme() = %q, want %q", got, SchemeAES256GCMPBKDF2V1)
	}
	assertDiskEncrypted(t, st, fx)
	assertFixtureIntact(t, st, fx)

	// Reopening with pw1 works; plaintext fails scheme check; wrong passphrase fails auth.
	stPW1, err := Open(Options{Dir: st.Dir(), Protector: pw1})
	if err != nil {
		t.Fatalf("Open pw1: %v", err)
	}
	assertFixtureIntact(t, stPW1, fx)

	stPlain, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatalf("Open plain: %v", err)
	}
	if err := stPlain.VerifySecrets(); !errors.Is(err, ErrUnsupportedSecretScheme) {
		t.Fatalf("plain VerifySecrets err = %v, want ErrUnsupportedSecretScheme", err)
	}

	stWrong, err := Open(Options{Dir: st.Dir(), Protector: pwWrong})
	if err != nil {
		t.Fatalf("Open wrong: %v", err)
	}
	if err := stWrong.VerifySecrets(); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong VerifySecrets err = %v, want ErrWrongPassphrase", err)
	}

	// Creating a new bookmark after migration uses pw1 automatically.
	newBM, err := st.Bookmarks.Create(Bookmark{
		Name:           "PostMigrate",
		Host:           "post.example.invalid",
		ServerPassword: "post-migrate-secret",
	})
	if err != nil {
		t.Fatalf("Create post-migrate bookmark: %v", err)
	}
	bmRaw, err := os.ReadFile(st.BookmarksPath())
	if err != nil || strings.Contains(string(bmRaw), "post-migrate-secret") {
		t.Fatalf("post-migrate bookmark leaked plaintext on disk: err=%v", err)
	}
	if got, err := stPW1.Bookmarks.Get(newBM.ID); err != nil || got.ServerPassword != "post-migrate-secret" {
		t.Fatalf("stPW1 could not open post-migrate bookmark: %+v err=%v", got, err)
	}

	// 2. Passphrase1 -> Plaintext.
	if err := st.MigrateSecretProtector(PlaintextProtector{}); err != nil {
		t.Fatalf("Migrate pw1 -> Plaintext: %v", err)
	}
	if got := st.Protector().Scheme(); got != SchemePlaintext {
		t.Fatalf("Protector().Scheme() = %q, want %q", got, SchemePlaintext)
	}
	bmPlainRaw, err := os.ReadFile(st.BookmarksPath())
	if err != nil || !strings.Contains(string(bmPlainRaw), "srv-secret-alpha") || strings.Contains(string(bmPlainRaw), SchemeAES256GCMPBKDF2V1) {
		t.Fatalf("bookmarks.json was not restored to plaintext: err=%v", err)
	}
	stReopenPlain, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatalf("reopen plain: %v", err)
	}
	assertFixtureIntact(t, stReopenPlain, fx)

	// 3. Plaintext -> Passphrase1 -> Passphrase2 (rotation).
	if err := st.MigrateSecretProtector(pw1); err != nil {
		t.Fatalf("Migrate Plaintext -> pw1 (2nd): %v", err)
	}
	if err := st.MigrateSecretProtector(pw2); err != nil {
		t.Fatalf("Migrate pw1 -> pw2: %v", err)
	}
	assertDiskEncrypted(t, st, fx)
	assertFixtureIntact(t, st, fx)

	if err := stPW1.VerifySecrets(); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("old pw1 VerifySecrets after rotation err = %v, want ErrWrongPassphrase", err)
	}
	stPW2, err := Open(Options{Dir: st.Dir(), Protector: pw2})
	if err != nil {
		t.Fatalf("Open pw2: %v", err)
	}
	assertFixtureIntact(t, stPW2, fx)

	// Migrating an empty store does not create files lazily, yet updates active protector.
	empty := openTestStore(t)
	if err := empty.MigrateSecretProtector(pw1); err != nil {
		t.Fatalf("Migrate empty store: %v", err)
	}
	if got := empty.Protector().Scheme(); got != SchemeAES256GCMPBKDF2V1 {
		t.Fatalf("empty store Protector().Scheme() = %q, want %q", got, SchemeAES256GCMPBKDF2V1)
	}
	if _, err := os.Stat(empty.IdentitiesPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty migration should not create identities.json, got err=%v", err)
	}
	if _, err := os.Stat(empty.BookmarksPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty migration should not create bookmarks.json, got err=%v", err)
	}
	if err := empty.VerifySecrets(); err != nil {
		t.Fatalf("empty VerifySecrets: %v", err)
	}
}

func TestStoreMigrateFailureLeavesDiskAndProtectorUntouched(t *testing.T) {
	fx := seedMigrationStore(t)
	st := fx.store
	pw1 := newFastTestPassphraseProtector(t, "initial-pass")
	pw2 := newFastTestPassphraseProtector(t, "next-pass")

	if err := st.MigrateSecretProtector(pw1); err != nil {
		t.Fatalf("setup migrate pw1: %v", err)
	}

	origIDBytes, err := os.ReadFile(st.IdentitiesPath())
	if err != nil {
		t.Fatalf("read orig identities.json: %v", err)
	}
	origBMBytes, err := os.ReadFile(st.BookmarksPath())
	if err != nil {
		t.Fatalf("read orig bookmarks.json: %v", err)
	}

	assertUnchanged := func(label string) {
		t.Helper()
		gotID, err := os.ReadFile(st.IdentitiesPath())
		if err != nil || !bytes.Equal(gotID, origIDBytes) {
			t.Fatalf("%s: identities.json changed or unreadable: err=%v", label, err)
		}
		gotBM, err := os.ReadFile(st.BookmarksPath())
		if err != nil || !bytes.Equal(gotBM, origBMBytes) {
			t.Fatalf("%s: bookmarks.json changed or unreadable: err=%v", label, err)
		}
		if st.Protector() != pw1 || st.Identities.protector != pw1 || st.Bookmarks.protector != pw1 {
			t.Fatalf("%s: active protector switched despite failure", label)
		}
	}

	// Nil store and nil target protector.
	var nilStore *Store
	if err := nilStore.MigrateSecretProtector(pw2); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("nil store err = %v, want ErrInvalidArgument", err)
	}
	if err := st.MigrateSecretProtector(nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("nil protector err = %v, want ErrInvalidArgument", err)
	}
	assertUnchanged("nil args")

	// Failing current protector (wrong passphrase opened against encrypted disk).
	stWrong, err := Open(Options{Dir: st.Dir(), Protector: newFastTestPassphraseProtector(t, "wrong-current")})
	if err != nil {
		t.Fatalf("Open wrong: %v", err)
	}
	if err := stWrong.MigrateSecretProtector(pw2); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong current migrate err = %v, want ErrWrongPassphrase", err)
	}
	assertUnchanged("wrong current")

	// Failing target Seal.
	sealBoom := errors.New("boom seal")
	if err := st.MigrateSecretProtector(stubProtector{
		scheme: "stub-seal-fail",
		sealFn: func([]byte) (SecretEnvelope, error) { return SecretEnvelope{}, sealBoom },
	}); !errors.Is(err, sealBoom) {
		t.Fatalf("seal failure err = %v, want %v", err, sealBoom)
	}
	assertUnchanged("seal failure")

	// Target Open returns corrupted bytes (round-trip check failure).
	if err := st.MigrateSecretProtector(stubProtector{
		scheme: "stub-bad-roundtrip",
		sealFn: func(b []byte) (SecretEnvelope, error) {
			return SecretEnvelope{Scheme: "stub-bad-roundtrip", Data: string(b)}, nil
		},
		openFn: func(env SecretEnvelope) ([]byte, error) {
			return []byte(env.Data + "-corrupt"), nil
		},
	}); !errors.Is(err, ErrCorruptSecretEnvelope) {
		t.Fatalf("bad round-trip err = %v, want ErrCorruptSecretEnvelope", err)
	}
	assertUnchanged("bad roundtrip")

	// Simulate write failure on 1st file (identities.json) and 2nd file (bookmarks.json).
	origWriteJSON := writeJSONAtomicFn
	origWriteFile := writeFileAtomicFn
	t.Cleanup(func() {
		writeJSONAtomicFn = origWriteJSON
		writeFileAtomicFn = origWriteFile
	})

	writeFail := errors.New("injected write error")
	calls := 0
	writeJSONAtomicFn = func(path string, v any, perm os.FileMode) error {
		calls++
		if calls == 1 {
			return writeFail
		}
		return origWriteJSON(path, v, perm)
	}
	if err := st.MigrateSecretProtector(pw2); !errors.Is(err, writeFail) {
		t.Fatalf("1st write failure err = %v, want %v", err, writeFail)
	}
	assertUnchanged("1st write failure")

	// 1st write succeeds (identities.json overwritten), 2nd fails (bookmarks.json) -> rollback restores identities.json.
	calls = 0
	writeJSONAtomicFn = func(path string, v any, perm os.FileMode) error {
		calls++
		if calls == 2 {
			return writeFail
		}
		return origWriteJSON(path, v, perm)
	}
	if err := st.MigrateSecretProtector(pw2); !errors.Is(err, writeFail) {
		t.Fatalf("2nd write failure err = %v, want %v", err, writeFail)
	}
	assertUnchanged("2nd write rollback")
	assertFixtureIntact(t, st, fx)

	// If rollback itself also fails, both errors are joined and returned.
	calls = 0
	rollbackFail := errors.New("injected rollback error")
	writeFileAtomicFn = func(path string, data []byte, perm os.FileMode) error {
		return rollbackFail
	}
	err = st.MigrateSecretProtector(pw2)
	if !errors.Is(err, writeFail) || !errors.Is(err, rollbackFail) {
		t.Fatalf("expected joined write+rollback error, got %v", err)
	}
	if st.Protector() != pw1 {
		t.Fatal("active protector switched despite write+rollback failure")
	}
}

func TestStoreMigrateConcurrentSerialization(t *testing.T) {
	fx := seedMigrationStore(t)
	st := fx.store
	pwA := newFastTestPassphraseProtector(t, "pass-a")
	pwB := newFastTestPassphraseProtector(t, "pass-b")

	// Start encrypted with pwA, then call VerifySecrets, Protector, and concurrent no-op/matching migrations.
	if err := st.MigrateSecretProtector(pwA); err != nil {
		t.Fatalf("initial migrate: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				if err := st.VerifySecrets(); err != nil {
					t.Errorf("goroutine %d VerifySecrets: %v", idx, err)
					return
				}
				_ = st.Protector().Scheme()
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := st.MigrateSecretProtector(pwB); err != nil {
			t.Errorf("concurrent MigrateSecretProtector(pwB): %v", err)
		}
	}()
	// Wait for all goroutines — VerifySecrets might see either pwA or pwB depending on interleaving,
	// so assert final consistency with pwB after Wait.
	wg.Wait()
	assertFixtureIntact(t, st, fx)
}
