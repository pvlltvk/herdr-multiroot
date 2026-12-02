// Package selfcopy keeps a copy of the multiroot binary at a path that
// survives upgrades. herdr installs each plugin version in a new directory
// and removes the old one, so a path recorded for later (herdr's resume
// command, the agents' session hooks) must not point into an install.
package selfcopy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// beforePublish lets tests hold an operation just before its copy becomes
// visible at the destination.
var beforePublish = func(string) {}

// Path is the copy's path under the plugin's data dir.
func Path(dataDir string) string { return filepath.Join(dataDir, "bin", "multiroot") }

// Sync makes dst an executable copy of src, replacing anything else there,
// a symlink included. The replacement is a new file renamed over dst, so a
// running copy keeps its file and no reader sees a partial one. A copy
// takes its source's mtime, so a copy of the same size and mtime is taken
// as current without reading either binary.
func Sync(src, dst string) error {
	cur, err := os.Lstat(dst)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		srcInfo, err := os.Stat(src)
		if err != nil {
			return err
		}
		if os.SameFile(srcInfo, cur) {
			return nil
		}
		if usable(cur) {
			if srcInfo.Size() == cur.Size() && srcInfo.ModTime().Equal(cur.ModTime()) {
				return nil
			}
			equal, err := sameContent(src, dst, srcInfo.Size(), cur.Size())
			if err != nil {
				return err
			}
			if equal {
				return os.Chtimes(dst, srcInfo.ModTime(), srcInfo.ModTime())
			}
		}
	}
	tmp, err := writeTemp(src, dst)
	if err != nil {
		return err
	}
	beforePublish("sync")
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Seed makes dst an executable copy of src only when dst does not exist. It
// publishes by hard link, which fails if a copy appeared meanwhile, so it
// never replaces a copy another run made. An entry at dst that is not an
// executable file, a symlink included, is an error: it is not replaced and
// cannot be recorded.
func Seed(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return checkUsable(dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := writeTemp(src, dst)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	beforePublish("seed")
	if err := os.Link(tmp, dst); errors.Is(err, fs.ErrExist) {
		return checkUsable(dst)
	} else if err != nil {
		return err
	}
	return nil
}

// usable reports whether fi, from Lstat, is a copy multiroot can record:
// an executable file of its own, not a link that may lead into an install.
func usable(fi fs.FileInfo) bool { return fi.Mode().IsRegular() && fi.Mode().Perm() == 0o755 }

func checkUsable(dst string) error {
	fi, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	if !usable(fi) {
		return fmt.Errorf("%s is not an executable file (%v)", dst, fi.Mode())
	}
	return nil
}

// sameContent compares src with dst, stopping at the first difference.
func sameContent(src, dst string, srcSize, dstSize int64) (bool, error) {
	if srcSize != dstSize {
		return false, nil
	}
	a, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer func() { _ = a.Close() }()
	b, err := os.Open(dst)
	if err != nil {
		return false, err
	}
	defer func() { _ = b.Close() }()
	ended := func(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }
	bufA, bufB := make([]byte, 256<<10), make([]byte, 256<<10)
	for {
		n, errA := io.ReadFull(a, bufA)
		m, errB := io.ReadFull(b, bufB)
		switch {
		case n != m || !bytes.Equal(bufA[:n], bufB[:m]):
			return false, nil
		case ended(errA) && ended(errB):
			return true, nil
		case errA != nil && !ended(errA):
			return false, errA
		case errB != nil && !ended(errB):
			return false, errB
		}
	}
}

// writeTemp copies src into a new executable file next to dst and returns
// its path; on error nothing is left behind.
func writeTemp(src, dst string) (path string, err error) {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	srcInfo, err := in.Stat()
	if err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = out.Close()
			_ = os.Remove(out.Name())
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return "", fmt.Errorf("copy %s: %w", src, err)
	}
	if err := out.Chmod(0o755); err != nil {
		return "", err
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Chtimes(out.Name(), srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
		return "", err
	}
	return out.Name(), nil
}
