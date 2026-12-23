//go:build (linux && !android && !ohos) || (darwin && !ios)

package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Stage on the installation filesystem. One atomic exchange leaves the old
// version inside our private directory until the replacement has started.
func installArchive(ctx context.Context, file *os.File, platform string, old installedTarget, exe string, start func(string) error) error {
	target := old.path
	if platform != runtime.GOOS+"-"+runtime.GOARCH {
		return fmt.Errorf("wrong update platform %q", platform)
	}
	dir, err := os.MkdirTemp(filepath.Dir(target), ".wespeak-install-*")
	if err != nil {
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.RemoveAll(dir)
		}
	}()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	staged, err := prepareNativeUpdate(ctx, file, root)
	root.Close()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = swapInstall(target, staged); err != nil {
		return fmt.Errorf("exchange update: %w", err)
	}
	// RENAME_EXCHANGE can even swap a directory for a file. Never delete
	// what we swapped out unless it is the same installation we checked.
	if !old.matches(staged) {
		err = fmt.Errorf("installation changed during update")
	} else if start != nil {
		err = start(exe)
	}
	if err != nil {
		if rollbackErr := swapInstall(target, staged); rollbackErr != nil {
			keepBackup = true
			return fmt.Errorf("%w (restore %s: %v)", err, staged, rollbackErr)
		}
		return fmt.Errorf("update failed, previous version restored: %w", err)
	}
	return nil
}
