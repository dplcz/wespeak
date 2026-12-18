package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const defaultGitHubRepoBase = "https://github.com/dplcz/wespeak"

// --- UpdateService JSON DTOs ---

type CheckUpdateReq struct {
	MirrorPrefix string `json:"mirrorPrefix,omitempty"`
}

type UpdateInfoDTO struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	IsDevBuild     bool   `json:"isDevBuild"`
	PublishedAt    string `json:"publishedAt,omitempty"`
	Notes          string `json:"notes,omitempty"`
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	AssetName      string `json:"assetName,omitempty"`
	AssetSize      int64  `json:"assetSize,omitempty"`
	AssetSHA256    string `json:"assetSha256,omitempty"`
	CanSelfUpdate  bool   `json:"canSelfUpdate"`
	UsedMirror     bool   `json:"usedMirror"`
}

type DownloadUpdateReq struct {
	Version      string `json:"version"`
	AssetName    string `json:"assetName"`
	ExpectedHash string `json:"expectedHash"`
	ExpectedSize int64  `json:"expectedSize,omitempty"`
	MirrorPrefix string `json:"mirrorPrefix,omitempty"`
}

type DownloadUpdateResp struct {
	StagedPath string `json:"stagedPath"`
	Version    string `json:"version"`
}

type CancelUpdateReq struct{}

type CancelUpdateResp struct {
	Canceled bool `json:"canceled"`
}

type ApplyUpdateReq struct {
	StagedPath string `json:"stagedPath"`
}

type ApplyUpdateResp struct {
	ExecutablePath string `json:"executablePath"`
}

// UpdateService implements manual update checks, Ed25519 manifest verification,
// optional mirror-prefix routing with direct fallback, SHA-256 download verification,
// and atomic in-place executable replacement.
type UpdateService struct {
	app          *App
	repoBase     string
	pubKeyBase64 string
	platformKey  string
	currentVerFn func() string
	exePathFn    func() (string, error)

	mu           sync.Mutex
	cancelActive context.CancelFunc
}

func newUpdateService(app *App) *UpdateService {
	return &UpdateService{
		app:          app,
		repoBase:     defaultGitHubRepoBase,
		pubKeyBase64: defaultUpdatePublicKeyBase64,
		platformKey:  runtime.GOOS + "-" + runtime.GOARCH,
		currentVerFn: func() string { return BuildVersion },
		exePathFn:    currentExecutablePath,
	}
}

func (s *UpdateService) cancel() bool {
	s.mu.Lock()
	cancel := s.cancelActive
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// Check fetches latest.json and latest.json.sig from GitHub Releases (optionally via MirrorPrefix
// with automatic fallback to direct GitHub), verifies the Ed25519 signature, and compares versions.
func (s *UpdateService) Check(ctx context.Context, req CheckUpdateReq) (UpdateInfoDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client, cleanup := newUpdateHTTPClient(15 * time.Second)
	defer cleanup()

	base := strings.TrimRight(s.repoBase, "/")
	manifestRawURL := base + "/releases/latest/download/latest.json"
	sigRawURL := base + "/releases/latest/download/latest.json.sig"

	candidates, err := buildCandidateURLs(manifestRawURL, req.MirrorPrefix)
	if err != nil {
		return UpdateInfoDTO{}, newError(ErrCodeInvalidArgument, err.Error(), err)
	}
	sigCandidates, _ := buildCandidateURLs(sigRawURL, req.MirrorPrefix)

	var (
		manifest   *releaseManifest
		usedMirror bool
		lastErr    error
	)
	for i := range candidates {
		if ctx.Err() != nil {
			return UpdateInfoDTO{}, mapError(ctx.Err())
		}
		mBytes, err := httpGetSmall(ctx, client, candidates[i].url, 1<<20, s.currentVer())
		if err != nil {
			lastErr = err
			continue
		}
		sBytes, err := httpGetSmall(ctx, client, sigCandidates[i].url, 4<<10, s.currentVer())
		if err != nil {
			lastErr = err
			continue
		}
		parsed, err := verifyAndParseManifest(mBytes, sBytes, s.pubKeyBase64)
		if err != nil {
			lastErr = err
			continue
		}
		manifest = parsed
		usedMirror = candidates[i].isMirror
		break
	}
	if manifest == nil {
		if ctx.Err() != nil {
			return UpdateInfoDTO{}, mapError(ctx.Err())
		}
		if errors.Is(lastErr, errUpdateVerify) {
			return UpdateInfoDTO{}, newError(ErrCodeUpdateVerifyFailed, lastErr.Error(), lastErr)
		}
		msg := "failed to check for updates"
		if lastErr != nil {
			msg = lastErr.Error()
		}
		return UpdateInfoDTO{}, newError(ErrCodeUpdateCheckFailed, msg, lastErr)
	}

	curVer := s.currentVer()
	isDev := curVer == "" || curVer == "dev"
	hasUpdate := isDev || compareSemver(manifest.Version, curVer) > 0

	platformKey := s.platformKey
	if platformKey == "" {
		platformKey = runtime.GOOS + "-" + runtime.GOARCH
	}
	asset, hasAsset := manifest.Assets[platformKey]

	canSelf := false
	if hasAsset && strings.HasPrefix(platformKey, "windows-") {
		if exePath, err := s.exePath(); err == nil && isDirWritable(filepath.Dir(exePath)) {
			canSelf = true
		}
	}

	return UpdateInfoDTO{
		CurrentVersion: curVer,
		LatestVersion:  manifest.Version,
		HasUpdate:      hasUpdate,
		IsDevBuild:     isDev,
		PublishedAt:    manifest.PublishedAt,
		Notes:          manifest.Notes,
		ReleaseURL:     fmt.Sprintf("%s/releases/tag/%s", base, url.PathEscape(manifest.Version)),
		AssetName:      asset.Name,
		AssetSize:      asset.Size,
		AssetSHA256:    asset.SHA256,
		CanSelfUpdate:  canSelf,
		UsedMirror:     usedMirror,
	}, nil
}

// Download streams the release binary into <exe>.new alongside the current executable
// and verifies its SHA-256 digest against the verified manifest hash.
func (s *UpdateService) Download(ctx context.Context, req DownloadUpdateReq) (DownloadUpdateResp, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(req.Version) == "" || strings.TrimSpace(req.AssetName) == "" || strings.TrimSpace(req.ExpectedHash) == "" {
		return DownloadUpdateResp{}, invalidArg("version, assetName, and expectedHash are required")
	}

	exePath, err := s.exePath()
	if err != nil {
		return DownloadUpdateResp{}, newError(ErrCodeUpdateDownloadFailed, err.Error(), err)
	}
	if !isDirWritable(filepath.Dir(exePath)) {
		return DownloadUpdateResp{}, newError(ErrCodeUpdateDirReadOnly, "executable directory is not writable", nil)
	}

	dlCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if s.cancelActive != nil {
		s.cancelActive()
	}
	s.cancelActive = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.cancelActive = nil
		s.mu.Unlock()
	}()

	base := strings.TrimRight(s.repoBase, "/")
	rawURL := fmt.Sprintf("%s/releases/download/%s/%s", base, url.PathEscape(req.Version), url.PathEscape(req.AssetName))
	candidates, err := buildCandidateURLs(rawURL, req.MirrorPrefix)
	if err != nil {
		return DownloadUpdateResp{}, newError(ErrCodeInvalidArgument, err.Error(), err)
	}

	stagedPath := exePath + ".new"
	client, cleanup := newUpdateHTTPClient(0)
	defer cleanup()

	var lastErr error
	for _, cand := range candidates {
		if dlCtx.Err() != nil {
			_ = os.Remove(stagedPath)
			return DownloadUpdateResp{}, mapError(dlCtx.Err())
		}
		if err := s.downloadAndVerifyOne(dlCtx, client, cand.url, stagedPath, req.ExpectedSize, req.ExpectedHash); err != nil {
			_ = os.Remove(stagedPath)
			if dlCtx.Err() != nil {
				return DownloadUpdateResp{}, mapError(dlCtx.Err())
			}
			lastErr = err
			continue
		}
		s.emitProgress(UpdateProgressEvent{
			Stage:           "ready",
			DownloadedBytes: req.ExpectedSize,
			TotalBytes:      req.ExpectedSize,
			Percent:         100,
		})
		return DownloadUpdateResp{
			StagedPath: stagedPath,
			Version:    req.Version,
		}, nil
	}

	if errors.Is(lastErr, errUpdateVerify) {
		return DownloadUpdateResp{}, newError(ErrCodeUpdateVerifyFailed, lastErr.Error(), lastErr)
	}
	msg := "failed to download update"
	if lastErr != nil {
		msg = lastErr.Error()
	}
	return DownloadUpdateResp{}, newError(ErrCodeUpdateDownloadFailed, msg, lastErr)
}

// CancelDownload cancels an in-progress update download, if any.
func (s *UpdateService) CancelDownload(_ context.Context, _ CancelUpdateReq) (CancelUpdateResp, error) {
	return CancelUpdateResp{Canceled: s.cancel()}, nil
}

// Apply atomically swaps the running executable with the verified staged binary.
// On Windows NTFS, renaming a running .exe is natively permitted without shell scripts.
func (s *UpdateService) Apply(_ context.Context, req ApplyUpdateReq) (ApplyUpdateResp, error) {
	stagedPath := strings.TrimSpace(req.StagedPath)
	if stagedPath == "" {
		return ApplyUpdateResp{}, invalidArg("stagedPath is required")
	}
	exePath, err := s.exePath()
	if err != nil {
		return ApplyUpdateResp{}, newError(ErrCodeUpdateApplyFailed, err.Error(), err)
	}
	cleanStaged := filepath.Clean(stagedPath)
	cleanExe := filepath.Clean(exePath)
	if !strings.EqualFold(filepath.Dir(cleanStaged), filepath.Dir(cleanExe)) || !strings.HasSuffix(strings.ToLower(cleanStaged), ".new") {
		return ApplyUpdateResp{}, invalidArg("stagedPath must be a .new file alongside the running executable")
	}
	if _, err := os.Stat(cleanStaged); err != nil {
		return ApplyUpdateResp{}, newError(ErrCodeUpdateApplyFailed, fmt.Sprintf("staged binary missing: %v", err), err)
	}

	backupPath := cleanExe + ".old"
	_ = os.Remove(backupPath)

	if err := os.Rename(cleanExe, backupPath); err != nil {
		return ApplyUpdateResp{}, newError(ErrCodeUpdateApplyFailed, fmt.Sprintf("backup current executable: %v", err), err)
	}
	if err := os.Rename(cleanStaged, cleanExe); err != nil {
		_ = os.Rename(backupPath, cleanExe)
		return ApplyUpdateResp{}, newError(ErrCodeUpdateApplyFailed, fmt.Sprintf("promote staged executable: %v", err), err)
	}
	return ApplyUpdateResp{ExecutablePath: cleanExe}, nil
}

func (s *UpdateService) downloadAndVerifyOne(ctx context.Context, client *http.Client, targetURL, dstPath string, expectedSize int64, expectedHash string) error {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	httpReq.Header.Set("User-Agent", "WeSpeak/"+s.currentVer())

	resp, err := client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http %d", resp.StatusCode)
	}

	total := expectedSize
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	lastEmit := time.Time{}

	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			now := time.Now()
			if now.Sub(lastEmit) >= 100*time.Millisecond {
				lastEmit = now
				pct := 0.0
				if total > 0 {
					pct = float64(downloaded) * 100 / float64(total)
					if pct > 99.9 {
						pct = 99.9
					}
				}
				s.emitProgress(UpdateProgressEvent{
					Stage:           "downloading",
					DownloadedBytes: downloaded,
					TotalBytes:      total,
					Percent:         pct,
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}

	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	closed = true

	s.emitProgress(UpdateProgressEvent{
		Stage:           "verifying",
		DownloadedBytes: downloaded,
		TotalBytes:      total,
		Percent:         100,
	})
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, strings.TrimSpace(expectedHash)) {
		return fmt.Errorf("%w: sha256 mismatch (got %s, want %s)", errUpdateVerify, actualHash, expectedHash)
	}
	return nil
}

func (s *UpdateService) currentVer() string {
	if s.currentVerFn != nil {
		return s.currentVerFn()
	}
	return BuildVersion
}

func (s *UpdateService) exePath() (string, error) {
	if s.exePathFn != nil {
		return s.exePathFn()
	}
	return currentExecutablePath()
}

func (s *UpdateService) emitProgress(ev UpdateProgressEvent) {
	if s.app != nil && s.app.bus != nil {
		s.app.bus.publish(Event{
			Name:    EventUpdateProgress,
			At:      time.Now().UTC(),
			Payload: ev,
		})
	}
}

type candidateURL struct {
	url      string
	isMirror bool
}

func buildCandidateURLs(rawURL, mirrorPrefix string) ([]candidateURL, error) {
	prefix := strings.TrimSpace(mirrorPrefix)
	if prefix == "" {
		return []candidateURL{{url: rawURL, isMirror: false}}, nil
	}
	u, err := url.Parse(prefix)
	if err != nil || u.Host == "" {
		return nil, errors.New("mirror prefix must be a valid URL")
	}
	isLocal := u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"
	if u.Scheme != "https" && !(u.Scheme == "http" && isLocal) {
		return nil, errors.New("mirror prefix must use https://")
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return []candidateURL{
		{url: prefix + rawURL, isMirror: true},
		{url: rawURL, isMirror: false},
	}, nil
}

func newUpdateHTTPClient(timeout time.Duration) (*http.Client, func()) {
	tr := &http.Transport{
		Proxy: resolveUpdateProxy,
		DialContext: (&net.Dialer{
			Timeout:   8 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		MaxIdleConns:          2,
	}
	return &http.Client{Transport: tr, Timeout: timeout}, tr.CloseIdleConnections
}

func httpGetSmall(ctx context.Context, client *http.Client, targetURL string, maxBytes int64, ver string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WeSpeak/"+ver)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func currentExecutablePath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, nil
	}
	return p, nil
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".wespeak-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
