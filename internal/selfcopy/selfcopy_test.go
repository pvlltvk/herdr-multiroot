package selfcopy

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func writeFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s: no inode", path)
	}
	return st.Ino
}

// assertCopy checks that dst holds want and is executable by everyone.
func assertCopy(t *testing.T, dst string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		if len(got)+len(want) > 200 {
			t.Errorf("%s has %d bytes, not the %d bytes wanted", dst, len(got), len(want))
		} else {
			t.Errorf("%s = %q, want %q", dst, got, want)
		}
	}
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("%s mode = %v, want 0755", dst, fi.Mode().Perm())
	}
}

func assertSameMtime(t *testing.T, src, dst string) {
	t.Helper()
	a, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !a.ModTime().Equal(b.ModTime()) {
		t.Errorf("%s mtime = %v, want the source's %v", dst, b.ModTime(), a.ModTime())
	}
}

// assertNoTemps checks that nothing but the copy is left in its dir.
func assertNoTemps(t *testing.T, dst string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(dst))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(dst) {
			t.Errorf("leftover %s in %s", e.Name(), filepath.Dir(dst))
		}
	}
}

func paths(t *testing.T) (src, dst string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "install", "bin", "multiroot"), Path(filepath.Join(dir, "data"))
}

// pauseAt makes the next publish of op wait until the returned release is
// called; reached is closed once it waits.
func pauseAt(t *testing.T, op string) (reached <-chan struct{}, release func()) {
	t.Helper()
	r, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	beforePublish = func(o string) {
		if o == op {
			once.Do(func() { close(r); <-gate })
		}
	}
	t.Cleanup(func() { beforePublish = func(string) {} })
	return r, sync.OnceFunc(func() { close(gate) })
}

// waitPaused waits until the operation reports reached, failing the test if
// it returns without publishing through the pause.
func waitPaused(t *testing.T, reached <-chan struct{}, done <-chan error) {
	t.Helper()
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("returned without reaching the publish step: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the publish step")
	}
}

func TestPath(t *testing.T) {
	if got, want := Path("/d/herdr/plugins/multiroot"), "/d/herdr/plugins/multiroot/bin/multiroot"; got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

func TestSeedCreatesMissingCopy(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary A"), 0o700)

	if err := Seed(src, dst); err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary A"))
	assertNoTemps(t, dst)
}

func TestSeedLeavesExistingCopy(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B, newer"), 0o755)
	writeFile(t, dst, []byte("binary A"), 0o755)
	before := inode(t, dst)

	if err := Seed(src, dst); err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary A"))
	if inode(t, dst) != before {
		t.Error("Seed replaced an existing copy")
	}
	assertNoTemps(t, dst)
}

func TestSeedNeverOverwritesACopyPublishedMeanwhile(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary A, run by hand"), 0o755)
	srcB := filepath.Join(filepath.Dir(src), "multiroot-b")
	writeFile(t, srcB, []byte("binary B, started by herdr"), 0o755)
	reached, release := pauseAt(t, "seed")
	defer release()

	done := make(chan error, 1)
	go func() { done <- Seed(src, dst) }()
	waitPaused(t, reached, done)
	if err := Sync(srcB, dst); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary B, started by herdr"))
	assertNoTemps(t, dst)
}

func TestSyncReplacesDifferentCopy(t *testing.T) {
	for name, old := range map[string][]byte{
		"other size": []byte("binary A, older"),
		"same size":  []byte("binary X"),
	} {
		t.Run(name, func(t *testing.T) {
			src, dst := paths(t)
			writeFile(t, src, []byte("binary B"), 0o755)
			writeFile(t, dst, old, 0o755)
			before := inode(t, dst)

			if err := Sync(src, dst); err != nil {
				t.Fatal(err)
			}
			assertCopy(t, dst, []byte("binary B"))
			if inode(t, dst) == before {
				t.Error("the copy was rewritten in place, want a new file")
			}
			assertNoTemps(t, dst)
		})
	}
}

func TestSyncCreatesMissingCopy(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B"), 0o700)

	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary B"))
	assertNoTemps(t, dst)
}

func TestSyncLeavesEqualCopy(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B"), 0o755)
	writeFile(t, dst, []byte("binary B"), 0o755)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(dst, old, old); err != nil {
		t.Fatal(err)
	}
	before := inode(t, dst)

	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	if inode(t, dst) != before {
		t.Errorf("an equal copy was rewritten: inode %d → %d", before, inode(t, dst))
	}
	assertCopy(t, dst, []byte("binary B"))
	assertSameMtime(t, src, dst)
}

func TestCopiesTakeTheSourceMtime(t *testing.T) {
	for name, keep := range map[string]func(src, dst string) error{"Sync": Sync, "Seed": Seed} {
		t.Run(name, func(t *testing.T) {
			src, dst := paths(t)
			writeFile(t, src, []byte("binary B"), 0o755)
			old := time.Now().Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(src, old, old); err != nil {
				t.Fatal(err)
			}

			if err := keep(src, dst); err != nil {
				t.Fatal(err)
			}
			assertSameMtime(t, src, dst)
		})
	}
}

// Every copy carries its source's mtime, so a copy of the same size and
// mtime is current without reading either binary.
func TestSyncTrustsSizeAndMtime(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B"), 0o755)
	writeFile(t, dst, []byte("binary X"), 0o755)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, p := range []string{src, dst} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary X"))
}

func TestSyncReplacesASymlink(t *testing.T) {
	for name, target := range map[string]bool{"to an install": true, "dangling": false} {
		t.Run(name, func(t *testing.T) {
			src, dst := paths(t)
			writeFile(t, src, []byte("binary B"), 0o755)
			install := filepath.Join(t.TempDir(), "multiroot")
			if target {
				writeFile(t, install, []byte("binary B"), 0o755)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(install, dst); err != nil {
				t.Fatal(err)
			}

			if err := Sync(src, dst); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Lstat(dst)
			if err != nil {
				t.Fatal(err)
			}
			if !fi.Mode().IsRegular() {
				t.Errorf("%s is %v, want a regular file", dst, fi.Mode())
			}
			assertCopy(t, dst, []byte("binary B"))
			if target {
				assertCopy(t, install, []byte("binary B"))
			}
		})
	}
}

// unusableEntries makes, at dst, each thing that is not a copy multiroot can
// run or record.
var unusableEntries = map[string]func(t *testing.T, dst string){
	"directory": func(t *testing.T, dst string) {
		t.Helper()
		writeFile(t, filepath.Join(dst, "keep"), []byte("x"), 0o644)
	},
	"not executable": func(t *testing.T, dst string) {
		t.Helper()
		writeFile(t, dst, []byte("binary A"), 0o644)
	},
	"dangling symlink": func(t *testing.T, dst string) {
		t.Helper()
		symlink(t, filepath.Join(t.TempDir(), "gone"), dst)
	},
	"symlink to an install": func(t *testing.T, dst string) {
		t.Helper()
		install := filepath.Join(t.TempDir(), "multiroot")
		writeFile(t, install, []byte("binary A"), 0o755)
		symlink(t, install, dst)
	},
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestSeedRefusesAnUnusableEntry(t *testing.T) {
	for name, makeEntry := range unusableEntries {
		t.Run(name, func(t *testing.T) {
			src, dst := paths(t)
			writeFile(t, src, []byte("binary B"), 0o755)
			makeEntry(t, dst)
			before, err := os.Lstat(dst)
			if err != nil {
				t.Fatal(err)
			}

			if err := Seed(src, dst); err == nil {
				t.Fatal("Seed accepted an entry it cannot use")
			}
			after, err := os.Lstat(dst)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Errorf("Seed changed the entry: %v → %v", before.Mode(), after.Mode())
			}
		})
	}
}

func TestSeedRefusesAnUnusableEntryMadeMeanwhile(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B"), 0o755)
	reached, release := pauseAt(t, "seed")
	defer release()

	done := make(chan error, 1)
	go func() { done <- Seed(src, dst) }()
	waitPaused(t, reached, done)
	writeFile(t, dst, []byte("binary A"), 0o644)
	release()
	if err := <-done; err == nil {
		t.Fatal("Seed accepted a non-executable file made meanwhile")
	}
}

func TestSyncFixesANonExecutableCopy(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B"), 0o755)
	writeFile(t, dst, []byte("binary B"), 0o644)

	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary B"))
}

func TestSyncKeepsTheOldCopyWholeUntilItPublishes(t *testing.T) {
	src, dst := paths(t)
	writeFile(t, src, []byte("binary B, newer and longer"), 0o755)
	writeFile(t, dst, []byte("binary A"), 0o755)
	reached, release := pauseAt(t, "sync")
	defer release()

	done := make(chan error, 1)
	go func() { done <- Sync(src, dst) }()
	waitPaused(t, reached, done)
	assertCopy(t, dst, []byte("binary A"))
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertCopy(t, dst, []byte("binary B, newer and longer"))
}

func TestSyncFailureLeavesTheOldCopy(t *testing.T) {
	t.Run("copy is a directory", func(t *testing.T) {
		src, dst := paths(t)
		writeFile(t, src, []byte("binary B"), 0o755)
		writeFile(t, filepath.Join(dst, "keep"), []byte("x"), 0o644)

		if err := Sync(src, dst); err == nil {
			t.Fatal("Sync onto a directory succeeded")
		}
		if _, err := os.Stat(filepath.Join(dst, "keep")); err != nil {
			t.Errorf("the directory was touched: %v", err)
		}
		assertNoTemps(t, dst)
	})
	t.Run("dir not writable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes anywhere")
		}
		src, dst := paths(t)
		writeFile(t, src, []byte("binary B"), 0o755)
		writeFile(t, dst, []byte("binary A"), 0o755)
		dir := filepath.Dir(dst)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

		if err := Sync(src, dst); err == nil {
			t.Fatal("Sync into a read-only dir succeeded")
		}
		assertCopy(t, dst, []byte("binary A"))
		assertNoTemps(t, dst)
	})
}

func TestRunFromTheCopyItself(t *testing.T) {
	_, dst := paths(t)
	writeFile(t, dst, []byte("binary A"), 0o755)
	link := filepath.Join(t.TempDir(), "multiroot")
	if err := os.Symlink(dst, link); err != nil {
		t.Fatal(err)
	}
	before := inode(t, dst)

	for _, src := range []string{dst, link} {
		if err := Sync(src, dst); err != nil {
			t.Errorf("Sync(%s): %v", src, err)
		}
		if err := Seed(src, dst); err != nil {
			t.Errorf("Seed(%s): %v", src, err)
		}
	}
	if inode(t, dst) != before {
		t.Error("the copy was replaced by itself")
	}
	assertNoTemps(t, dst)
}

func TestConcurrentSyncs(t *testing.T) {
	src, dst := paths(t)
	want := bytes.Repeat([]byte("binary B "), 100_000)
	writeFile(t, src, want, 0o755)
	writeFile(t, dst, []byte("binary A"), 0o755)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() { errs <- Sync(src, dst) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	assertCopy(t, dst, want)
	assertNoTemps(t, dst)
}
