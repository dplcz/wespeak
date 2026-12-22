package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"ts3client/internal/ts3mock"
)

func TestIdentityQRRoundTrip(t *testing.T) {
	ctx := context.Background()
	open := func() *IdentityService {
		app, err := NewApp(AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.Close() })
		return app.Identity
	}
	desktop, phone := open(), open()
	req := CreateIdentityReq{Name: "测试 #1", DefaultNickname: "玩家一", PhoneticNickname: "Test", MinSecurityLevel: 8}
	source, err := desktop.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	old, err := phone.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	export, err := desktop.ExportINI(ctx, ExportIdentityINIReq{IDOrName: source.ID})
	if err != nil {
		t.Fatal(err)
	}
	code, err := EncodeIdentityQR(export.Content)
	if err != nil {
		t.Fatal(err)
	}
	q, err := ParseIdentityQR(code)
	if err != nil || q.Name != source.Name || q.UID != source.UID {
		t.Fatal("preview did not match the exporting identity")
	}
	if data, err := json.Marshal(q); err != nil || strings.Contains(string(data), "identity=") {
		t.Fatal("preview must not serialize the private identity")
	}
	before, err := phone.List(ctx, ListIdentitiesReq{})
	if err != nil || len(before.Identities) != 1 {
		t.Fatal("preview modified storage")
	}
	imported, err := q.Import(ctx, phone)
	if err != nil || imported.UID != source.UID || imported.KeyOffset != source.KeyOffset ||
		imported.DefaultNickname != source.DefaultNickname || imported.PhoneticNickname != source.PhoneticNickname ||
		imported.Name == old.Name || imported.IsDefault {
		t.Fatal("import should preserve source identity and disambiguate name while retaining local default")
	}
	if _, err := q.Import(ctx, phone); CodeOf(err) != ErrCodeAlreadyExists {
		t.Fatal("duplicate UID was not rejected")
	}
	after, err := phone.List(ctx, ListIdentitiesReq{})
	if err != nil || len(after.Identities) != 2 {
		t.Fatal("unexpected identity count after duplicate scan")
	}

	t.Run("concurrent imports", func(t *testing.T) {
		const workers = 8
		dest := open()
		start := make(chan struct{})
		done := make(chan error, workers)
		for range workers {
			go func() {
				<-start
				_, err := q.Import(ctx, dest)
				done <- err
			}()
		}
		close(start)
		var added int
		for range workers {
			if err := <-done; err == nil {
				added++
			} else if CodeOf(err) != ErrCodeAlreadyExists {
				t.Error("expected duplicate UID error")
			}
		}
		list, err := dest.List(ctx, ListIdentitiesReq{})
		if err != nil || added != 1 || len(list.Identities) != 1 || list.Identities[0].UID != source.UID {
			t.Fatal("concurrent imports of one identity must create exactly one record")
		}
		if _, err := dest.ImportINI(ctx, ImportIdentityINIReq{Content: export.Content}); err != nil {
			t.Fatal("regular INI import must preserve existing duplicate UID behavior")
		}
	})

	wrap := func(ini string) string {
		return identityQRPrefix + base64.RawStdEncoding.EncodeToString([]byte(ini))
	}
	for i, bad := range []string{
		"", "https://example.invalid", strings.Replace(code, ":1:", ":2:", 1),
		code + "\n", code + "%", code + strings.Repeat("x", 2048),
		wrap("[Identity]\nid=demo\nidentity=test-private-secret\nnickname=\n"),
		wrap(export.Content + "nickname=extra\n"),
		wrap(strings.Replace(export.Content, req.Name, "a\u202eb", 1)),
		wrap(string([]byte{0xff})),
	} {
		if _, err := ParseIdentityQR(bad); err == nil || strings.Contains(err.Error(), "test-private-secret") {
			t.Fatalf("case %d: invalid QR was accepted or disclosed", i)
		}
	}
}
