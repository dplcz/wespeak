package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagLoggerArchivesCrashBuildsReportAndClears(t *testing.T) {
	cfgDir := t.TempDir()
	logDir := filepath.Join(cfgDir, diagLogDirName)
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Simulate a fatal crash file left by the previous launch.
	prevTrace := "fatal error: concurrent map writes\ngoroutine 1 [running]:\nmain.main()\n"
	if err := os.WriteFile(filepath.Join(logDir, diagCrashLogName), []byte(prevTrace), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := initDiagLogger(cfgDir)
	if err != nil {
		t.Fatalf("initDiagLogger failed: %v", err)
	}
	defer func() { _ = d.Close() }()

	if !d.HasCrashRecord() {
		t.Fatal("expected HasCrashRecord() to be true after archiving previous crash")
	}
	d.Logger().Printf("[voice] WARN playback open failed: test")

	summary := d.StatusSummary(false)
	if !strings.Contains(summary, "异常崩溃记录") {
		t.Fatalf("unexpected status summary: %q", summary)
	}

	report := string(d.BuildExportReport("0.2.0", "WeSpeak 0.2.0 | Android 15 (API 35)", []diagSection{
		{Title: "Android Exit Reasons (API 30+)", Body: "reason=CRASH_NATIVE status=11"},
		{Title: "Kotlin/JVM Crash Log", Body: "java.lang.IllegalStateException: boom"},
	}))
	for _, want := range []string{
		"=== WeSpeak Diagnostic Report ===",
		"Device: WeSpeak 0.2.0 | Android 15 (API 35)",
		"reason=CRASH_NATIVE status=11",
		"java.lang.IllegalStateException: boom",
		"fatal error: concurrent map writes",
		"[voice] WARN playback open failed: test",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("report missing %q:\n%s", want, report)
		}
	}

	if err := d.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if d.HasCrashRecord() {
		t.Fatal("expected HasCrashRecord() to be false after Clear")
	}
}

func TestRotatingFileRotatesAtMaxBytes(t *testing.T) {
	dir := t.TempDir()
	cur := filepath.Join(dir, "app.log")
	prev := filepath.Join(dir, "app.log.1")
	r, err := openRotatingFile(cur, prev, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.close() }()

	if _, err := r.Write([]byte(strings.Repeat("a", 40) + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte(strings.Repeat("b", 40) + "\n")); err != nil {
		t.Fatal(err)
	}

	prevBytes, err := os.ReadFile(prev)
	if err != nil || !strings.Contains(string(prevBytes), "aaaa") {
		t.Fatalf("expected rotated backup containing first line, err=%v content=%q", err, string(prevBytes))
	}
	curBytes, err := os.ReadFile(cur)
	if err != nil || !strings.Contains(string(curBytes), "bbbb") {
		t.Fatalf("expected active log containing second line, err=%v content=%q", err, string(curBytes))
	}
}
