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

	// Serialize the signed offer, staged download and installation. Cancellation
	// uses a separate mutex so it can interrupt a blocked HTTP read.
	op           sync.Mutex
	offer        UpdateInfoDTO
	staged       string
	installed    installedTarget
	mu           sync.Mutex
	cancelActive context.CancelFunc
	closed       bool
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

func (s *UpdateService) close() {
	s.mu.Lock()
	s.closed = true
	if s.cancelActive != nil {
		s.cancelActive()
	}
	s.mu.Unlock()
	// Wait for an exchange or rollback before exiting the old process.
	s.op.Lock()
	s.discardStage()
	s.op.Unlock()
}

// Check fetches latest.json and latest.json.sig from GitHub Releases (optionally via MirrorPrefix
// with automatic fallback to direct GitHub), verifies the Ed25519 signature, and compares versions.
func (s *UpdateService) Check(ctx context.Context, req CheckUpdateReq) (UpdateInfoDTO, error) {
	s.op.Lock()
	defer s.op.Unlock()
	s.discardStage()
	s.offer = UpdateInfoDTO{}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s.mu.Lock()
	if s.closed {
		cancel()
	}
	s.cancelActive = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cancelActive = nil
		s.mu.Unlock()
	}()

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

	asset, hasAsset := manifest.Assets[s.platformKey]
	target, targetErr := s.installTarget()
	canSelf := hasAsset && validUpdateAsset(asset) && targetErr == nil && isDirWritable(filepath.Dir(target))
	s.offer = UpdateInfoDTO{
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
	}
	return s.offer, nil
}

func (s *UpdateService) discardStage() {
	if s.staged != "" {
		_ = os.Remove(s.staged)
		s.staged = ""
		s.installed = installedTarget{}
	}
}

// Download accepts only the asset from the last verified, newer release.
func (s *UpdateService) Download(ctx context.Context, req DownloadUpdateReq) (DownloadUpdateResp, error) {
	s.op.Lock()
	defer s.op.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(req.Version) == "" || strings.TrimSpace(req.AssetName) == "" || strings.TrimSpace(req.ExpectedHash) == "" {
		return DownloadUpdateResp{}, invalidArg("version, assetName, and expectedHash are required")
	}

	offer := s.offer
	if !offer.HasUpdate || !offer.CanSelfUpdate || req.Version != offer.LatestVersion ||
		req.AssetName != offer.AssetName || !strings.EqualFold(req.ExpectedHash, offer.AssetSHA256) ||
		(req.ExpectedSize != 0 && req.ExpectedSize != offer.AssetSize) {
		return DownloadUpdateResp{}, invalidArg("request does not match the verified update")
	}
	req.ExpectedSize = offer.AssetSize
	target, err := s.installTarget()
	if err != nil {
		return DownloadUpdateResp{}, newError(ErrCodeUpdateDownloadFailed, err.Error(), err)
	}
	if !isDirWritable(filepath.Dir(target)) {
		return DownloadUpdateResp{}, newError(ErrCodeUpdateDirReadOnly, "executable directory is not writable", nil)
	}
	installed, err := inspectTarget(target, s.platformKey == "darwin-arm64")
	if err != nil {
		return DownloadUpdateResp{}, newError(ErrCodeUpdateDownloadFailed, err.Error(), err)
	}

	s.discardStage()
	dlCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	s.mu.Lock()
	if s.closed {
		cancel()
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

	client, cleanup := newUpdateHTTPClient(0)
	defer cleanup()

	var lastErr error
	for _, cand := range candidates {
		if dlCtx.Err() != nil {
			return DownloadUpdateResp{}, mapError(dlCtx.Err())
		}
		f, err := os.CreateTemp(filepath.Dir(target), ".wespeak-download-*")
		if err != nil {
			return DownloadUpdateResp{}, newError(ErrCodeUpdateDownloadFailed, err.Error(), err)
		}
		stagedPath := f.Name()
		err = s.downloadAndVerifyOne(dlCtx, client, cand.url, f, req.ExpectedSize, req.ExpectedHash)
		if err == nil && s.platformKey == "windows-amd64" {
			err = os.Rename(stagedPath, target+".new")
			if err == nil {
				stagedPath = target + ".new"
			}
		}
		if err != nil || dlCtx.Err() != nil {
			_ = os.Remove(stagedPath)
			if dlCtx.Err() != nil {
				return DownloadUpdateResp{}, mapError(dlCtx.Err())
			}
			lastErr = err
			continue
		}
		s.staged = stagedPath
		s.installed = installed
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

func (s *UpdateService) downloadAndVerifyOne(ctx context.Context, client *http.Client, targetURL string, f *os.File, expectedSize int64, expectedHash string) error {
	defer f.Close()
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

	if resp.ContentLength >= 0 && resp.ContentLength != expectedSize {
		return fmt.Errorf("%w: unexpected content length", errUpdateVerify)
	}
	total := expectedSize

	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	lastEmit := time.Time{}

	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if downloaded+int64(n) > expectedSize {
				return fmt.Errorf("%w: oversized asset", errUpdateVerify)
			}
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
	if downloaded != expectedSize {
		return fmt.Errorf("%w: truncated asset", errUpdateVerify)
	}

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
