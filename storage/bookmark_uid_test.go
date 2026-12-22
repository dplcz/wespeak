package storage

import (
	"testing"
	"time"
)

func TestBookmarkServerUIDBoundToOriginalEndpoint(t *testing.T) {
	store := openTestStore(t).Bookmarks
	bm, err := store.Create(Bookmark{Name: "Team", Host: "voice.example.org", ServerPassword: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	record := func(addr, uid, want string) {
		t.Helper()
		if err := store.MarkServerConnected(bm.ID, addr, uid, time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := store.Get(bm.ID)
		if err != nil || got.ServerUID != want || got.ServerPassword != bm.ServerPassword {
			t.Fatalf("server UID = %q, want %q, err %v", got.ServerUID, want, err)
		}
	}
	record("other.example.org:9987", "override", "")
	record(bm.Address(), "original", "original")
	record(bm.Address(), "replacement", "original")

	// An edit started before the handshake should preserve the learned UID.
	bm.Notes = "renamed"
	edited, err := store.Update(bm)
	if err != nil || edited.ServerUID != "original" {
		t.Fatalf("UID lost after editing metadata: %q, %v", edited.ServerUID, err)
	}
	edited.Port++
	edited, err = store.Update(edited)
	if err != nil || edited.ServerUID != "" {
		t.Fatalf("UID retained after changing the port: %q, %v", edited.ServerUID, err)
	}
	record(bm.Address(), "original", "") // Late completion for old endpoint.
	record(edited.Address(), "next", "next")
}
