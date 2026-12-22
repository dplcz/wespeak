//go:build darwin && !ios

package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func prepareNativeUpdate(ctx context.Context, file *os.File, root *os.Root) (string, error) {
	if err := unpackMac(file, root); err != nil {
		return "", err
	}
	bundle := filepath.Join(root.Name(), "WeSpeak.app")
	cmd := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", `-R=identifier "io.github.dplcz.wespeak"`, bundle)
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("verify WeSpeak.app signature: %w", err)
	}
	return bundle, nil
}

func swapInstall(target, staged string) error {
	return unix.RenamexNp(target, staged, unix.RENAME_SWAP)
}
