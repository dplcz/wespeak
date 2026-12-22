//go:build (!linux && !darwin) || android || ios

package service

import (
	"context"
	"errors"
	"os"
)

func installArchive(context.Context, *os.File, string, installedTarget, string, func(string) error) error {
	return errors.ErrUnsupported
}
