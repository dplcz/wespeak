//go:build windows

package main

import (
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBuildElevatedRelaunchArgs(t *testing.T) {
	got := buildElevatedRelaunchArgs(4242, `C:\Users\Alice Smith\AppData\Roaming\TeamSpeak\WeSpeak`)
	want := []string{"-wait-pid", "4242", "-config-dir", `C:\Users\Alice Smith\AppData\Roaming\TeamSpeak\WeSpeak`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildElevatedRelaunchArgs = %#v, want %#v", got, want)
	}

	cmdLine := windows.ComposeCommandLine(got)
	if !strings.Contains(cmdLine, `-wait-pid 4242 -config-dir "C:\Users\Alice Smith\AppData\Roaming\TeamSpeak\WeSpeak"`) {
		t.Fatalf("unexpected composed command line: %q", cmdLine)
	}

	gotNoDir := buildElevatedRelaunchArgs(100, "   ")
	wantNoDir := []string{"-wait-pid", "100"}
	if !reflect.DeepEqual(gotNoDir, wantNoDir) {
		t.Fatalf("buildElevatedRelaunchArgs(blank dir) = %#v, want %#v", gotNoDir, wantNoDir)
	}

	gotNoPID := buildElevatedRelaunchArgs(0, `D:\cfg`)
	wantNoPID := []string{"-config-dir", `D:\cfg`}
	if !reflect.DeepEqual(gotNoPID, wantNoPID) {
		t.Fatalf("buildElevatedRelaunchArgs(zero pid) = %#v, want %#v", gotNoPID, wantNoPID)
	}
}
