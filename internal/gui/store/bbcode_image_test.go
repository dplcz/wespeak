package store

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 50, G: 150, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestValidateBBCodeURL(t *testing.T) {
	allowed := []string{
		"https://example.com",
		"http://example.com/path?a=1&b=2#frag",
		"HTTPS://Example.COM/foo",
		`  "https://example.com/quoted"  `,
		`'http://example.com/single'`,
		"https://example.com/中文路径",
	}
	for _, raw := range allowed {
		got, ok := ValidateBBCodeURL(raw)
		if !ok || (!strings.HasPrefix(got, "http://") && !strings.HasPrefix(got, "https://")) {
			t.Fatalf("expected %q to be allowed, got (%q, %v)", raw, got, ok)
		}
	}

	rejected := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
		"file:///C:/Windows/System32/cmd.exe",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"ms-msdt:/id",
		"//evil.com/path",
		`\\server\share\file.exe`,
		`C:\Windows\notepad.exe`,
		"/etc/passwd",
		"http://example.com/\r\nX-Inject: 1",
		"https://example.com/has space",
		"https://",
		"http://",
		"https://bad\\host.example",
		"https://example.com/" + strings.Repeat("a", maxBBCodeURLLen),
	}
	for _, raw := range rejected {
		if got, ok := ValidateBBCodeURL(raw); ok {
			t.Fatalf("expected %q to be rejected, got %q", raw, got)
		}
	}
}

func TestValidateBBCodeImageURLAndBlockedIPs(t *testing.T) {
	if _, ok := ValidateBBCodeImageURL("https://cdn.example.com/pic.png"); !ok {
		t.Fatal("expected public https image URL to be allowed")
	}
	blockedURLs := []string{
		"javascript:alert(1)",
		"file:///tmp/a.png",
		`C:\Users\me\secret.png`,
		"http://localhost/img.png",
		"https://sub.localhost/img.png",
		"http://printer.local/img.png",
		"http://127.0.0.1:8080/img.png",
		"http://127.1/img.png",
		"http://2130706433/img.png",
		"http://0x7f000001/img.png",
		"http://0177.0.0.1/img.png",
		"http://0.0.0.0/img.png",
		"http://[::1]/img.png",
		"http://[::ffff:127.0.0.1]/img.png",
		"http://10.0.0.5/img.png",
		"http://172.16.0.1/img.png",
		"http://192.168.1.1/img.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/img.png",
	}
	for _, raw := range blockedURLs {
		if got, ok := ValidateBBCodeImageURL(raw); ok {
			t.Fatalf("expected image URL %q to be blocked, got %q", raw, got)
		}
	}

	publicIP := netip.MustParseAddr("93.184.216.34")
	if isBlockedIP(publicIP) {
		t.Fatalf("expected public IP %s to be allowed", publicIP)
	}
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.0.1", "169.254.169.254", "100.64.0.1", "::1", "::ffff:127.0.0.1", "fe80::1", "fc00::1"} {
		if !isBlockedIP(netip.MustParseAddr(s)) {
			t.Fatalf("expected IP %s to be blocked", s)
		}
	}
}

func TestFetchAndSanitizeBBCodeImageLimits(t *testing.T) {
	validPNG := makeTestPNG(t, 800, 600)
	var redirectHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(validPNG)
		case "/too-large.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bytes.Repeat([]byte{0x01}, MaxBBCodeImageBytes+64))
		case "/content-len-too-large.png":
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", fmt.Sprintf("%d", MaxBBCodeImageBytes+10))
			w.WriteHeader(http.StatusOK)
		case "/svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
		case "/fake-html.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte(`<html><body>not an image</body></html>`))
		case "/bomb.png":
			// Valid PNG header claiming 4000x4000 (exceeds maxBBCodeImageDim=2048).
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{
				0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
				0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
				0x00, 0x00, 0x0f, 0xa0, // width = 4000
				0x00, 0x00, 0x0f, 0xa0, // height = 4000
				0x08, 0x02, 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x00,
			})
		case "/slow.png":
			time.Sleep(300 * time.Millisecond)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(validPNG)
		case "/redirect-local":
			redirectHits.Add(1)
			http.Redirect(w, r, "http://127.0.0.1:1/secret.png", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Valid PNG downloads and scales down proportionally within 512x384.
	img, status := fetchAndSanitizeBBCodeImage(context.Background(), srv.Client(), srv.URL+"/ok.png", true)
	if status != RemoteImageReady || img == nil {
		t.Fatalf("expected RemoteImageReady with image, got status=%v img=%v", status, img)
	}
	if img.Bounds().Dx() > maxBBCodeImageRenderedW || img.Bounds().Dy() > maxBBCodeImageRenderedH {
		t.Fatalf("expected scaled bounds <= %dx%d, got %dx%d", maxBBCodeImageRenderedW, maxBBCodeImageRenderedH, img.Bounds().Dx(), img.Bounds().Dy())
	}

	// 2. Oversized body and Content-Length return RemoteImageTooLarge.
	if _, status := fetchAndSanitizeBBCodeImage(context.Background(), srv.Client(), srv.URL+"/too-large.png", true); status != RemoteImageTooLarge {
		t.Fatalf("expected RemoteImageTooLarge for oversized body, got %v", status)
	}
	if _, status := fetchAndSanitizeBBCodeImage(context.Background(), srv.Client(), srv.URL+"/content-len-too-large.png", true); status != RemoteImageTooLarge {
		t.Fatalf("expected RemoteImageTooLarge for oversized Content-Length, got %v", status)
	}

	// 3. SVG, spoofed HTML, and oversized-dimension decompression bomb fail safely.
	for _, path := range []string{"/svg", "/fake-html.png", "/bomb.png", "/missing.png"} {
		if _, status := fetchAndSanitizeBBCodeImage(context.Background(), srv.Client(), srv.URL+path, true); status != RemoteImageFailed {
			t.Fatalf("path %s: expected RemoteImageFailed, got %v", path, status)
		}
	}

	// 4. Context timeout aborts slow downloads.
	timeoutCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, status := fetchAndSanitizeBBCodeImage(timeoutCtx, srv.Client(), srv.URL+"/slow.png", true); status != RemoteImageFailed {
		t.Fatalf("expected RemoteImageFailed on timeout, got %v", status)
	}

	// 5. Production client blocks loopback directly and rejects redirects to loopback.
	if _, status := fetchAndSanitizeBBCodeImage(context.Background(), defaultBBCodeImageClient, srv.URL+"/ok.png", false); status != RemoteImageBlocked {
		t.Fatalf("expected production path to block loopback URL, got %v", status)
	}
	checkRedirectClient := *srv.Client()
	checkRedirectClient.CheckRedirect = defaultBBCodeImageClient.CheckRedirect
	if _, status := fetchAndSanitizeBBCodeImage(context.Background(), &checkRedirectClient, srv.URL+"/redirect-local", true); status != RemoteImageBlocked {
		t.Fatalf("expected redirect to loopback to return RemoteImageBlocked, got %v", status)
	}
	if redirectHits.Load() == 0 {
		t.Fatal("expected redirect endpoint to be hit before redirect guard blocked target")
	}
}

func TestAppStoreBBCodeImageCacheLifecycle(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	st := NewAppStore(app)
	defer st.Shutdown()

	updates := make(chan func(), 16)
	st.Dispatch = func(fn func()) { updates <- fn }
	st.ActiveSessionID = "sess-img"
	sess := st.SessionByID("sess-img")
	sess.State = service.ConnectionStateConnected

	// Blocked URL never touches cache or network.
	if res := st.BBCodeImage("file:///etc/passwd"); res.Status != RemoteImageBlocked {
		t.Fatalf("expected RemoteImageBlocked, got %v", res.Status)
	}
	if res := st.BBCodeImage("http://127.0.0.1:8080/a.png"); res.Status != RemoteImageBlocked {
		t.Fatalf("expected RemoteImageBlocked for loopback, got %v", res.Status)
	}

	// Use a custom RoundTripper on an injected test client so URL validation accepts public host without hitting internet.
	var hits atomic.Int32
	pngData := makeTestPNG(t, 64, 48)
	st.bbcodeImageClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			hits.Add(1)
			if req.URL.Path == "/fail.png" {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       http.NoBody,
				}, nil
			}
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "image/png")
			_, _ = rec.Write(pngData)
			return rec.Result(), nil
		}),
	}

	const okURL = "https://cdn.example.com/banner.png"
	if res := st.BBCodeImage(okURL); res.Status != RemoteImageLoading {
		t.Fatalf("expected initial status RemoteImageLoading, got %v", res.Status)
	}
	waitDispatch := func(cond func() bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !cond() {
			select {
			case fn := <-updates:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for dispatched image callback")
			}
		}
	}
	waitDispatch(func() bool {
		return st.BBCodeImage(okURL).Status == RemoteImageReady
	})
	if res := st.BBCodeImage(okURL); res.Bitmap == nil {
		t.Fatal("expected cached bitmap after load")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 fetch due to caching, got %d", hits.Load())
	}

	// Failed URL backs off for 1 minute without refetching.
	const failURL = "https://cdn.example.com/fail.png"
	_ = st.BBCodeImage(failURL)
	waitDispatch(func() bool {
		return st.BBCodeImage(failURL).Status == RemoteImageFailed
	})
	before := hits.Load()
	if res := st.BBCodeImage(failURL); res.Status != RemoteImageFailed {
		t.Fatalf("expected cached RemoteImageFailed backoff, got %v", res.Status)
	}
	if hits.Load() != before {
		t.Fatalf("expected failure backoff to prevent immediate refetch")
	}

	// Disconnect clears remote image cache.
	st.markSessionDisconnected("sess-img")
	if sess.remoteImages != nil {
		t.Fatal("expected disconnect to clear remote image cache")
	}
	if res := st.BBCodeImage(okURL); res.Status != RemoteImageIdle {
		t.Fatalf("expected RemoteImageIdle when disconnected, got %v", res.Status)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestBBCodeImageDiskCachePersistenceAndHostMessageReuse(t *testing.T) {
	configDir := t.TempDir()
	newStore := func(t *testing.T, rt roundTripFunc) (*AppStore, chan func(), func(func() bool)) {
		t.Helper()
		app, err := service.NewApp(service.AppOptions{
			ConfigDir:     configDir,
			DeviceManager: ts3mock.NewAudioDeviceManager(),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.Close() })
		st := NewAppStore(app)
		t.Cleanup(st.Shutdown)
		updates := make(chan func(), 16)
		st.Dispatch = func(fn func()) { updates <- fn }
		st.bbcodeImageClient = &http.Client{Transport: rt}
		st.ActiveSessionID = "sess-bb-disk"
		sess := st.SessionByID("sess-bb-disk")
		sess.State = service.ConnectionStateConnected
		wait := func(cond func() bool) {
			t.Helper()
			deadline := time.After(2 * time.Second)
			for !cond() {
				select {
				case fn := <-updates:
					fn()
				case <-deadline:
					t.Fatal("timed out waiting for dispatched BBCode image callback")
				}
			}
		}
		return st, updates, wait
	}

	const okURL = "https://cdn.example.com/persisted.png"
	const failURL = "https://cdn.example.com/missing.png"
	pngData := makeTestPNG(t, 64, 48)

	// 1. First store fetches okURL (cached on disk) and failURL (NOT cached on disk).
	var hits1 atomic.Int32
	st1, _, wait1 := newStore(t, func(req *http.Request) (*http.Response, error) {
		hits1.Add(1)
		if req.URL.Path == "/missing.png" {
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		}
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "image/png")
		_, _ = rec.Write(pngData)
		return rec.Result(), nil
	})
	_ = st1.BBCodeImage(okURL)
	wait1(func() bool { return st1.BBCodeImage(okURL).Status == RemoteImageReady })
	_ = st1.BBCodeImage(failURL)
	wait1(func() bool { return st1.BBCodeImage(failURL).Status == RemoteImageFailed })

	okKey, _ := bbcodeDiskKey(okURL)
	failKey, _ := bbcodeDiskKey(failURL)
	okPath := filepath.Join(configDir, "cache", bbcodeCacheNamespace, okKey+diskCacheExt)
	failPath := filepath.Join(configDir, "cache", bbcodeCacheNamespace, failKey+diskCacheExt)
	if info, err := os.Stat(okPath); err != nil || info.Size() == 0 {
		t.Fatalf("expected persisted BBCode image at %s, err=%v", okPath, err)
	}
	if _, err := os.Stat(failPath); !os.IsNotExist(err) {
		t.Fatalf("expected failed response NOT persisted to disk, err=%v", err)
	}

	// 2. Second store serves okURL for both BBCodeImage and HostMessageBBCodeImage with zero network calls.
	var hits2 atomic.Int32
	st2, _, wait2 := newStore(t, func(req *http.Request) (*http.Response, error) {
		hits2.Add(1)
		return &http.Response{StatusCode: http.StatusInternalServerError, Header: make(http.Header), Body: http.NoBody}, nil
	})
	if res := st2.BBCodeImage(okURL); res.Status != RemoteImageLoading {
		t.Fatalf("expected async RemoteImageLoading for disk hit, got %v", res.Status)
	}
	wait2(func() bool { return st2.BBCodeImage(okURL).Status == RemoteImageReady })
	if st2.BBCodeImage(okURL).Bitmap == nil {
		t.Fatal("expected bitmap loaded from disk cache")
	}

	st2.markSessionDisconnected("sess-bb-disk")
	st2.OpenHostMessageModal("", "Gate", "[img]"+okURL+"[/img]", true, false)
	if res := st2.HostMessageBBCodeImage(okURL); res.Status != RemoteImageLoading {
		t.Fatalf("expected async RemoteImageLoading for HostMessage disk hit, got %v", res.Status)
	}
	wait2(func() bool { return st2.HostMessageBBCodeImage(okURL).Status == RemoteImageReady })
	if st2.HostMessageBBCodeImage(okURL).Bitmap == nil {
		t.Fatal("expected HostMessageBBCodeImage bitmap reused from disk cache")
	}
	if hits2.Load() != 0 {
		t.Fatalf("expected 0 network calls on disk cache hits, got %d", hits2.Load())
	}

	// Blocked URL stays blocked even if a matching file exists on disk.
	const blockedURL = "http://127.0.0.1:8080/secret.png"
	blockedKey, _ := bbcodeDiskKey(blockedURL)
	if err := os.WriteFile(filepath.Join(configDir, "cache", bbcodeCacheNamespace, blockedKey+diskCacheExt), pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	if res := st2.HostMessageBBCodeImage(blockedURL); res.Status != RemoteImageBlocked {
		t.Fatalf("expected SSRF check to block loopback URL before disk cache, got %v", res.Status)
	}

	// 3. Corrupt disk file is deleted and re-fetched cleanly.
	if err := os.WriteFile(okPath, []byte("corrupt-bbcode-image"), 0o600); err != nil {
		t.Fatal(err)
	}
	var hits3 atomic.Int32
	st3, _, wait3 := newStore(t, func(req *http.Request) (*http.Response, error) {
		hits3.Add(1)
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "image/png")
		_, _ = rec.Write(pngData)
		return rec.Result(), nil
	})
	_ = st3.BBCodeImage(okURL)
	wait3(func() bool { return st3.BBCodeImage(okURL).Status == RemoteImageReady })
	if hits3.Load() != 1 {
		t.Fatalf("expected 1 refetch after corrupt file removal, got %d", hits3.Load())
	}
	repaired, err := os.ReadFile(okPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeAndBoundImage(repaired, maxBBCodeImageRenderedW, maxBBCodeImageRenderedH); !ok {
		t.Fatal("expected repaired BBCode disk cache file to decode cleanly")
	}

	// 4. Corrupt file whose remote now returns 404 is deleted and enters failure backoff.
	if err := os.WriteFile(failPath, []byte("corrupt-404"), 0o600); err != nil {
		t.Fatal(err)
	}
	var hits4 atomic.Int32
	st4, _, wait4 := newStore(t, func(req *http.Request) (*http.Response, error) {
		hits4.Add(1)
		return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
	})
	_ = st4.BBCodeImage(failURL)
	wait4(func() bool { return st4.BBCodeImage(failURL).Status == RemoteImageFailed })
	if _, err := os.Stat(failPath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt failed cache file deleted, err=%v", err)
	}
	_ = st4.BBCodeImage(failURL)
	if hits4.Load() != 1 {
		t.Fatalf("expected 1 fetch with backoff after corrupt 404, got %d", hits4.Load())
	}
}
