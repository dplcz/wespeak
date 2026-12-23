//go:build linux && !android && !ohos

package service

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func prepareNativeUpdate(_ context.Context, file *os.File, root *os.Root) (string, error) {
	return filepath.Join(root.Name(), "WeSpeak"), unpackLinux(file, root)
}

func swapInstall(target, staged string) error {
	return unix.Renameat2(unix.AT_FDCWD, target, unix.AT_FDCWD, staged, unix.RENAME_EXCHANGE)
}
