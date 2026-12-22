package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const macExecutable = "Contents/MacOS/WeSpeak"

// A second instance or a manual install may have replaced the old client
// while the download was in progress or awaiting confirmation.
type installedTarget struct {
	path string
	item os.FileInfo
	exe  os.FileInfo
}

func inspectTarget(path string, bundle bool) (installedTarget, error) {
	item, err := os.Lstat(path)
	if err != nil {
		return installedTarget{}, err
	}
	exe := item
	if bundle {
		if !item.IsDir() {
			return installedTarget{}, errors.New("not an application directory")
		}
		exe, err = os.Lstat(filepath.Join(path, macExecutable))
		if err != nil {
			return installedTarget{}, err
		}
	}
	if !exe.Mode().IsRegular() {
		return installedTarget{}, errors.New("not a regular executable")
	}
	return installedTarget{path, item, exe}, nil
}

func (old installedTarget) matches(path string) bool {
	if old.item == nil {
		return false
	}
	now, err := inspectTarget(path, old.item.IsDir())
	return err == nil && os.SameFile(old.item, now.item) && os.SameFile(old.exe, now.exe) &&
		old.exe.Size() == now.exe.Size() && old.exe.ModTime().Equal(now.exe.ModTime())
}

// A custom profile inside the application would be removed with the old
// bundle. Check both the path and resolved ancestors, even for a new profile
// that has not been written to disk yet.
func profileOutsideBundle(bundle, profile string) bool {
	app, err := filepath.EvalSymlinks(bundle)
	if err != nil {
		return false
	}
	dir, err := filepath.Abs(profile)
	if err != nil {
		return false
	}
	// macOS volumes are commonly case-insensitive.
	inside := func(parent, child string) bool {
		rel, err := filepath.Rel(strings.ToLower(parent), strings.ToLower(child))
		return err == nil && filepath.IsLocal(rel)
	}
	if inside(bundle, dir) {
		return false
	}
	for {
		resolved, err := filepath.EvalSymlinks(dir)
		if err == nil {
			return !inside(app, resolved)
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
			return false
		}
		dir = filepath.Dir(dir)
	}
}

func validUpdateAsset(asset releaseManifestAsset) bool {
	digest, err := hex.DecodeString(asset.SHA256)
	return err == nil && len(digest) == sha256.Size && asset.Size > 0 &&
		asset.Size <= 256<<20 && asset.Name != "" && !strings.ContainsAny(asset.Name, "/\\")
}

// On macOS the writable location is the parent of the bundle. Never write a
// temporary file inside an installed .app, which would break its code signature.
func (s *UpdateService) installTarget() (string, error) {
	exe, err := s.exePath()
	if err != nil {
		return "", err
	}
	exe = filepath.Clean(exe)
	switch s.platformKey {
	case "windows-amd64":
		return exe, nil
	case "linux-amd64":
		if filepath.Base(exe) == "WeSpeak" {
			return exe, nil
		}
	case "darwin-arm64":
		bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
		if strings.HasSuffix(bundle, ".app") && exe == filepath.Join(bundle, macExecutable) {
			if s.app != nil && s.app.store != nil && !profileOutsideBundle(bundle, s.app.ConfigDir()) {
				return "", errors.New("move the configuration directory outside WeSpeak.app before updating")
			}
			return bundle, nil
		}
	}
	return "", errors.New("no in-place update for this installation")
}

// Apply installs a previously verified download without starting the new client.
func (s *UpdateService) Apply(ctx context.Context, req ApplyUpdateReq) (ApplyUpdateResp, error) {
	return s.apply(ctx, req, nil)
}

// ApplyUpdateAndRestart lets the desktop start the new process while the old
// installation can still be restored. Keep callbacks out of the JSON facade.
func (a *App) ApplyUpdateAndRestart(ctx context.Context, req ApplyUpdateReq, start func(string) error) (ApplyUpdateResp, error) {
	return a.Update.apply(ctx, req, start)
}

func (s *UpdateService) apply(ctx context.Context, req ApplyUpdateReq, start func(string) error) (ApplyUpdateResp, error) {
	s.op.Lock()
	defer s.op.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if req.StagedPath == "" || req.StagedPath != s.staged {
		return ApplyUpdateResp{}, invalidArg("expected the verified staged download")
	}
	defer s.discardStage()
	target, err := s.installTarget()
	if err != nil || s.installed.path != target || !s.installed.matches(target) {
		return ApplyUpdateResp{}, invalidArg("installation changed since download")
	}
	if ctx.Err() != nil {
		return ApplyUpdateResp{}, mapError(ctx.Err())
	}
	file, err := s.openVerifiedStage()
	if err != nil {
		return ApplyUpdateResp{}, newError(ErrCodeUpdateVerifyFailed, err.Error(), err)
	}
	exe := target
	if s.platformKey == "windows-amd64" {
		file.Close()
		err = installWindows(target, s.staged, start)
	} else {
		defer file.Close()
		if s.platformKey == "darwin-arm64" {
			exe = filepath.Join(target, macExecutable)
		}
		err = installArchive(ctx, file, s.platformKey, s.installed, exe, start)
	}
	if err != nil {
		return ApplyUpdateResp{}, newError(ErrCodeUpdateApplyFailed, err.Error(), err)
	}
	s.offer = UpdateInfoDTO{}
	return ApplyUpdateResp{ExecutablePath: exe}, nil
}

// Recheck on the same handle used by the unpacker. The user may have left
// the downloaded update waiting for confirmation for an arbitrary time.
func (s *UpdateService) openVerifiedStage() (*os.File, error) {
	info, err := os.Lstat(s.staged)
	if err != nil || !info.Mode().IsRegular() || info.Size() != s.offer.AssetSize {
		return nil, errors.New("missing or changed staged update")
	}
	f, err := os.Open(s.staged)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) {
		f.Close()
		return nil, errors.New("staged update changed")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, s.offer.AssetSize+1))
	if err != nil || n != s.offer.AssetSize || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), s.offer.AssetSHA256) {
		f.Close()
		return nil, errors.New("staged update no longer matches manifest")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Windows keeps the running exe as .old until the child has waited for it.
func installWindows(target, staged string, start func(string) error) error {
	backup := target + ".old"
	if err := os.Rename(target, backup); err != nil {
		return fmt.Errorf("back up executable: %w", err)
	}
	err := os.Rename(staged, target)
	if err == nil && start != nil {
		err = start(target)
	}
	if err != nil {
		if restoreErr := os.Rename(backup, target); restoreErr != nil {
			return fmt.Errorf("%w (restore %s: %v)", err, backup, restoreErr)
		}
	}
	return err
}
