package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-C", dir}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

const backupRef = "refs/multiroot-backup/shop/fix-auth/20261101T120000Z"

// repoWithBackup is a repo with a commit and a backup ref over an extra file.
func repoWithBackup(t *testing.T, dir string) string {
	t.Helper()
	gitRepo(t, dir)
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "a.txt")
	git(t, dir, "commit", "-q", "-m", "multiroot: work left in shop/fix-auth")
	git(t, dir, "update-ref", backupRef, "HEAD")
	git(t, dir, "reset", "-q", "--hard", "HEAD^")
	return dir
}

func TestBackupsTable(t *testing.T) {
	newTestEnv(t)
	api := repoWithBackup(t, filepath.Join(t.TempDir(), "api"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := runMultiroot(t, "backups", "shop")
	if err != nil {
		t.Fatal(err)
	}

	if errOut != "" {
		t.Errorf("stderr = %q, want nothing", errOut)
	}
	lines := strings.Split(out, "\n")
	if got, want := strings.Fields(lines[0]), []string{"REPO", "TASK", "TIME", "FILES", "REF"}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("header %q, want columns %q", lines[0], want)
	}
	if got, want := strings.Fields(lines[1]), []string{"api", "fix-auth", "2026-11-01", "12:00", "UTC", "1", backupRef}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("row %q, want fields %q", lines[1], want)
	}
	for _, want := range []string{
		"git -C " + api + " show " + backupRef + " --stat",
		"git -C " + api + " checkout " + backupRef + " -- <path>",
		"git -C " + api + " branch <name> " + backupRef,
		"git -C " + api + " update-ref -d " + backupRef,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestBackupsJSON(t *testing.T) {
	newTestEnv(t)
	api := repoWithBackup(t, filepath.Join(t.TempDir(), "api"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}

	out, _, err := runMultiroot(t, "backups", "--json")
	if err != nil {
		t.Fatal(err)
	}

	var got []backupEntry
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output %q is not JSON: %v", out, err)
	}
	want := backupEntry{Repo: "api", Dir: api, Workspace: "shop", Task: "fix-auth", Time: "2026-11-01T12:00:00Z", Files: 1, Ref: backupRef}
	if len(got) != 1 || got[0] != want {
		t.Errorf("entries = %+v, want [%+v]", got, want)
	}
}

func TestBackupsNone(t *testing.T) {
	newTestEnv(t)
	api := gitRepo(t, filepath.Join(t.TempDir(), "api"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}

	out, _, err := runMultiroot(t, "backups")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "no backups" {
		t.Errorf("output %q, want no backups", out)
	}

	out, _, err = runMultiroot(t, "backups", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Errorf("--json output %q, want []", out)
	}
}

func TestBackupsWarnsAboutAMissingRepoAndListsTheRest(t *testing.T) {
	e := newTestEnv(t)
	api := repoWithBackup(t, filepath.Join(t.TempDir(), "api"))
	gone := filepath.Join(t.TempDir(), "gone")
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(e.workspaceFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, []byte("\n[[repos]]\npath = "+`"`+gone+`"`+"\n")...)
	if err := os.WriteFile(e.workspaceFile("shop"), b, 0o644); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := runMultiroot(t, "backups", "shop")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, backupRef) {
		t.Errorf("output %q lacks the backup of the repo that exists", out)
	}
	if !strings.Contains(errOut, "warning: repo gone: "+gone) {
		t.Errorf("stderr %q does not warn about %s", errOut, gone)
	}
}

func TestBackupsFails_WhenWorkspaceIsUnknown(t *testing.T) {
	newTestEnv(t)

	_, _, err := runMultiroot(t, "backups", "nope")

	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("err = %v, want an error naming nope", err)
	}
}
