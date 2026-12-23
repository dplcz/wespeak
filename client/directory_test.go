package client

import (
	"errors"
	"testing"

	"ts3client/internal/command"
)

func TestDirectoryResponseRouting(t *testing.T) {
	c := &Client{sessionGen: 7}
	r := &directoryRead{gen: 7, name: "notifyclientdbinfo"}
	c.directory.pending = r
	for _, tc := range []struct {
		gen  uint64
		wire string
	}{
		{6, "notifyclientdbinfo client_database_id=100 client_unique_identifier=stale"},
		{7, "notifyclientids clid=2 cluid=other"},
		{7, "notifyclientupdated clid=2 client_database_id=100 client_unique_identifier=other"},
		{7, "cid=20 channel_name=other"},
	} {
		if c.collectDirectory(tc.gen, command.Parse(tc.wire)) {
			t.Fatal("collected unrelated response")
		}
	}
	if len(r.rows) != 0 {
		t.Fatal("stale data leaked")
	}
	if !c.collectDirectory(7, command.Parse("client_database_id=100 client_unique_identifier=member client_nickname=My\\sName")) || len(r.rows) != 1 {
		t.Fatal("matching unnamed result not collected")
	}
	member, err := parseDirectoryMember(r.rows[0])
	if err != nil || member.DatabaseID != 100 || member.UID != "member" || member.Name != "My Name" {
		t.Fatalf("parsed result: %+v, %v", member, err)
	}
	c.sessionGen++
	if c.collectDirectory(7, command.Parse("notifyclientdbinfo client_database_id=100 client_unique_identifier=stale")) {
		t.Fatal("old pending read accepted after reconnect")
	}
	r = &directoryRead{gen: 8, name: "notifyclientdblist"}
	c.directory.pending = r
	if !c.collectDirectory(8, command.Parse("notifyclientdblist cldbid=1|cldbid=2")) || len(r.rows) != 2 {
		t.Fatal("multi-row result not collected")
	}
	c.collectDirectory(8, &command.Command{Name: r.name, Rows: make([]command.Row, directoryLimit)})
	if !errors.Is(r.err, ErrDirectoryLimit) || len(r.rows) != 2 {
		t.Fatal("oversize response was not rejected")
	}
}

func TestDirectoryMemberRejectsAmbiguousIDs(t *testing.T) {
	for _, wire := range []string{
		"cldbid=-1", "cldbid=0", "cldbid=18446744073709551616", "cldbid=300 client_database_id=301",
		"clid=65536", "cldbid=300 cluid=A client_unique_identifier=B", "client_nickname=noStableID",
	} {
		if _, err := parseDirectoryMember(command.Parse(wire).First()); !errors.Is(err, ErrDirectoryRecord) {
			t.Fatalf("unsafe identifier accepted: %s", wire)
		}
	}
}
