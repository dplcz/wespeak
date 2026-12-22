package service

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxUpdateBytes   = 512 << 20
	maxUpdateEntries = 4096
)

func validMember(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsAny(name, "\\:\x00")
}

// Only write regular files under the newly created staging directory. Never
// inherit ownership, special permissions or symbolic links from the archive.
func writeMember(root *os.Root, name string, src io.Reader, size int64, executable bool) error {
	local, err := filepath.Localize(name)
	if err != nil {
		return err
	}
	if err = root.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return err
	}
	mode := os.FileMode(0644)
	if executable {
		mode = 0755
	}
	out, err := root.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(src, size+1))
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

// The launcher, icon and license can be installed in separate, user-managed
// locations on Linux. Only the executable belongs to the in-app updater.
func unpackLinux(src io.Reader, root *os.Root) error {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: maxUpdateBytes + 1}
	tr := tar.NewReader(limited)
	found := false
	for i := 0; ; i++ {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if i >= maxUpdateEntries || !validMember(strings.TrimSuffix(h.Name, "/")) || h.Size > maxUpdateBytes {
			return errors.New("unexpected tar entry")
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return errors.New("unsupported tar entry type")
		}
		if h.Name != "bin/WeSpeak" {
			continue
		}
		if found || h.Size <= 0 {
			return errors.New("duplicate or empty Linux executable")
		}
		if err = writeMember(root, "WeSpeak", tr, h.Size, true); err != nil {
			return err
		}
		found = true
	}
	// Read through the gzip trailer so a truncated stream or bad CRC fails.
	if _, err = io.Copy(io.Discard, limited); err != nil {
		return err
	}
	if !found || limited.N == 0 {
		return errors.New("missing executable or oversized Linux update")
	}
	return nil
}

func unpackMac(src *os.File, root *os.Root) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(src, info.Size())
	if err != nil {
		return err
	}
	if len(zr.File) > maxUpdateEntries {
		return errors.New("too many bundle entries")
	}
	remaining := uint64(maxUpdateBytes)
	for _, entry := range zr.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !validMember(name) {
			return errors.New("invalid bundle path")
		}
		// ditto --sequesterRsrc puts AppleDouble metadata outside the bundle.
		if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if name != "WeSpeak.app" && !strings.HasPrefix(name, "WeSpeak.app/Contents/") && name != "WeSpeak.app/Contents" {
			return fmt.Errorf("unexpected path outside app contents: %q", name)
		}
		if entry.Mode().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > remaining {
			return errors.New("unsupported or oversized bundle entry")
		}
		remaining -= entry.UncompressedSize64
		r, err := entry.Open()
		if err != nil {
			return err
		}
		err = writeMember(root, name, r, int64(entry.UncompressedSize64), name == "WeSpeak.app/"+macExecutable)
		if err = errors.Join(err, r.Close()); err != nil {
			return err
		}
	}
	for _, name := range []string{macExecutable, "Contents/Info.plist"} {
		item, err := root.Lstat(filepath.Join("WeSpeak.app", name))
		if err != nil || !item.Mode().IsRegular() || item.Size() == 0 {
			return fmt.Errorf("missing bundle file %s", name)
		}
	}
	return nil
}
