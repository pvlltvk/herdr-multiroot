//go:build integration

package itest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestBackups(t *testing.T) {
	e := newEnv(t)
	api := e.repoWithCommit("api")
	e.mustMultiroot("ws", "add", "shop", api)

	if out := e.mustMultiroot("backups"); strings.TrimSpace(out) != "no backups" {
		t.Errorf("backups before any finish = %q, want no backups", out)
	}

	e.mustMultiroot("start", "shop", "t1", "--isolate", "--no-focus")
	wt := filepath.Join(e.path("d"), "herdr", "plugins", "multiroot", "worktrees", "shop", "t1", "api")
	if err := os.WriteFile(filepath.Join(wt, "notes.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "t1 agent to appear", func() bool { return e.statusOf("t1") == "unknown" })
	finished := e.mustMultiroot("finish", "shop", "t1", "--force")
	m := regexp.MustCompile(`saved work from api's worktree as (\S+)`).FindStringSubmatch(finished)
	if m == nil {
		t.Fatalf("finish output %q does not name the backup ref", finished)
	}
	ref := m[1]

	out := e.mustMultiroot("backups", "shop")

	row := strings.Fields(strings.Split(out, "\n")[1])
	if len(row) != 7 || row[0] != "api" || row[1] != "t1" || row[5] != "1" || row[6] != ref {
		t.Errorf("row %q, want repo api, task t1, 1 file and ref %s", row, ref)
	}
	if want := "git -C " + api + " show " + ref + " --stat"; !strings.Contains(out, want) {
		t.Errorf("output lacks %q:\n%s", want, out)
	}
	if got := e.git(api, "show", ref+":notes.txt"); got != "work" {
		t.Errorf("notes.txt in the backup = %q, want work", got)
	}
}
