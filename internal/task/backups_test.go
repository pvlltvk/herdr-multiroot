package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// saveBackup makes what a forced finish makes: a snapshot of the work tree
// under ref, or HEAD itself when snapshot is false.
func saveBackup(t *testing.T, repo, ref string, snapshot bool) {
	t.Helper()
	sha := headSHA(t, repo)
	if snapshot {
		var err error
		if sha, err = gitx.Snapshot(context.Background(), repo, nil, backupSubject+"shop/t"); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, repo, "update-ref", ref, sha)
}

func TestBackups(t *testing.T) {
	api := initRepo(t, "api")
	writeFile(t, filepath.Join(api, "a.txt"), "a\n")
	writeFile(t, filepath.Join(api, "dir", "b.txt"), "b\n")
	saveBackup(t, api, "refs/multiroot-backup/shop/fix-auth/20261101T120000Z", true)
	writeFile(t, filepath.Join(api, "a.txt"), "changed\n")
	saveBackup(t, api, "refs/multiroot-backup/shop/old/20260301T080000Z", true)
	saveBackup(t, api, "refs/multiroot-backup/shop/odd", false)
	web := initRepo(t, "web")
	saveBackup(t, web, "refs/multiroot-backup/shop/add-cache/20261102T093000Z", false)
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	shop := workspace.Workspace{Name: "shop", Repos: []workspace.Repo{
		{Path: api}, {Path: web, Name: "frontend"}, {Path: plain}, {Path: gone},
	}}
	m := &Manager{Workspaces: mapWorkspaces{"shop": shop, "blog": {Name: "blog", Repos: []workspace.Repo{{Path: web}}}}}

	got, err := m.Backups(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}

	want := []Backup{
		{Repo: "frontend", Dir: web, Ref: "refs/multiroot-backup/shop/add-cache/20261102T093000Z", Workspace: "shop", Task: "add-cache", Time: time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC), CommitsOnly: true},
		{Repo: "api", Dir: api, Ref: "refs/multiroot-backup/shop/fix-auth/20261101T120000Z", Workspace: "shop", Task: "fix-auth", Time: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), Files: 2},
		{Repo: "api", Dir: api, Ref: "refs/multiroot-backup/shop/old/20260301T080000Z", Workspace: "shop", Task: "old", Time: time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC), Files: 2},
		{Repo: "api", Dir: api, Ref: "refs/multiroot-backup/shop/odd", CommitsOnly: true},
	}
	if !reflect.DeepEqual(got.Backups, want) {
		t.Errorf("Backups =\n %+v\nwant\n %+v", got.Backups, want)
	}
	if len(got.Warnings) != 2 {
		t.Fatalf("warnings = %q, want one for plain and one for gone", got.Warnings)
	}
	for i, p := range []string{plain, gone} {
		if !strings.Contains(got.Warnings[i], p) || !strings.Contains(got.Warnings[i], "not a git repository") {
			t.Errorf("warning %q does not say %s is not a git repository", got.Warnings[i], p)
		}
	}
}

func TestBackups_AllWorkspaces(t *testing.T) {
	api := initRepo(t, "api")
	saveBackup(t, api, "refs/multiroot-backup/shop/t1/20261101T120000Z", false)
	web := initRepo(t, "web")
	saveBackup(t, web, "refs/multiroot-backup/blog/t2/20261102T120000Z", false)
	m := &Manager{Workspaces: mapWorkspaces{
		"shop": {Name: "shop", Repos: []workspace.Repo{{Path: api}}},
		"blog": {Name: "blog", Repos: []workspace.Repo{{Path: web}}},
	}}

	got, err := m.Backups(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Backups) != 2 || got.Backups[0].Task != "t2" || got.Backups[1].Task != "t1" {
		t.Errorf("Backups = %+v, want t2 then t1", got.Backups)
	}
}

func TestBackups_ListsSharedRepoOnce(t *testing.T) {
	api := initRepo(t, "api")
	saveBackup(t, api, "refs/multiroot-backup/shop/t1/20261101T120000Z", false)
	m := &Manager{Workspaces: mapWorkspaces{
		"shop": {Name: "shop", Repos: []workspace.Repo{{Path: api}}},
		"blog": {Name: "blog", Repos: []workspace.Repo{{Path: api}}},
	}}

	got, err := m.Backups(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Backups) != 1 {
		t.Errorf("Backups = %+v, want the one backup once", got.Backups)
	}
}

func TestBackups_NoneFound(t *testing.T) {
	api := initRepo(t, "api")
	m := &Manager{Workspaces: mapWorkspaces{"shop": {Name: "shop", Repos: []workspace.Repo{{Path: api}}}}}

	got, err := m.Backups(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Backups) != 0 || len(got.Warnings) != 0 {
		t.Errorf("Backups = %+v, want nothing", got)
	}
}

func TestBackups_UnknownWorkspace(t *testing.T) {
	m := &Manager{Workspaces: mapWorkspaces{}}

	_, err := m.Backups(context.Background(), "nope")

	if !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("err = %v, want workspace.ErrNotFound", err)
	}
}
