package store

import (
	"testing"

	"ts3client/service"
)

func TestUpdateMirrorPrefixValidationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	app, err := service.NewApp(service.AppOptions{ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	st := NewAppStore(app)
	defer st.WaitPrefs()

	// Reject plain http:// non-localhost mirror prefixes.
	if st.SaveUpdateMirrorPrefix("http://mirror.example.com/") {
		t.Fatal("expected plain http non-local mirror prefix to be rejected")
	}
	if st.Prefs.UpdateMirrorPrefix != "" {
		t.Fatalf("expected empty persisted prefix after rejection, got %q", st.Prefs.UpdateMirrorPrefix)
	}

	// Accept valid https:// mirror prefix and verify async prefs persistence round-trip.
	if !st.SaveUpdateMirrorPrefix("  https://gh.example.com/  ") {
		t.Fatal("expected valid https mirror prefix to be accepted")
	}
	if st.Prefs.UpdateMirrorPrefix != "https://gh.example.com/" {
		t.Fatalf("unexpected saved prefix: %q", st.Prefs.UpdateMirrorPrefix)
	}
	st.WaitPrefs()
	loaded := LoadGUIPrefs(dir)
	if loaded.UpdateMirrorPrefix != "https://gh.example.com/" {
		t.Fatalf("loaded UpdateMirrorPrefix = %q, want https://gh.example.com/", loaded.UpdateMirrorPrefix)
	}

	// ApplyEvent updates download progress while downloading.
	st.Update.Phase = UpdatePhaseDownloading
	st.ApplyEvent(service.Event{
		Name: service.EventUpdateProgress,
		Payload: service.UpdateProgressEvent{
			Stage:           "downloading",
			DownloadedBytes: 5 * 1024 * 1024,
			TotalBytes:      10 * 1024 * 1024,
			Percent:         50.0,
		},
	})
	if st.Update.DownloadedBytes != 5*1024*1024 || st.Update.Percent != 50.0 {
		t.Fatalf("unexpected progress state: %+v", st.Update)
	}

	st.ApplyEvent(service.Event{
		Name: service.EventUpdateProgress,
		Payload: service.UpdateProgressEvent{
			Stage:           "verifying",
			DownloadedBytes: 10 * 1024 * 1024,
			TotalBytes:      10 * 1024 * 1024,
			Percent:         100.0,
		},
	})
	if st.Update.Phase != UpdatePhaseVerifying {
		t.Fatalf("expected UpdatePhaseVerifying, got %q", st.Update.Phase)
	}

	// When a mirror fails verification, a direct retry must show cancelable progress again.
	st.ApplyEvent(service.Event{
		Name: service.EventUpdateProgress,
		Payload: service.UpdateProgressEvent{
			Stage:           "downloading",
			DownloadedBytes: 1024 * 1024,
			TotalBytes:      10 * 1024 * 1024,
			Percent:         10,
		},
	})
	if st.Update.Phase != UpdatePhaseDownloading || st.Update.Percent != 10 {
		t.Fatalf("expected direct retry progress, got %+v", st.Update)
	}
}
