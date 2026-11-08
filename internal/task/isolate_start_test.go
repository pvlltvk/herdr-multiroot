package task

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-C", dir}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func initRepoNoCommits(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	return dir
}

func initRepo(t *testing.T, name string) string {
	t.Helper()
	dir := initRepoNoCommits(t, name)
	commitFile(t, dir, "README.md", name+"\n")
	return dir
}

func commitFile(t *testing.T, repo, name, content string) {
	t.Helper()
	writeFile(t, filepath.Join(repo, name), content)
	runGit(t, repo, "add", name)
	runGit(t, repo, "commit", "-q", "-m", "add "+name)
}

func headSHA(t *testing.T, dir string) string {
	t.Helper()
	return runGit(t, dir, "rev-parse", "HEAD")
}

func isolateWorkspace(isolate bool, repos ...string) workspace.Workspace {
	ws := workspace.Workspace{Name: "shop", Isolate: isolate}
	for _, r := range repos {
		ws.Repos = append(ws.Repos, workspace.Repo{Path: r})
	}
	return ws
}

type isolateEnv struct {
	m     *Manager
	store *Store
	herdr *fakeHerdr
	ad    *fakeAdapter
	root  string
	ws    workspace.Workspace
}

func newIsolateEnv(t *testing.T, ws workspace.Workspace) *isolateEnv {
	t.Helper()
	f := &fakeHerdr{handlers: startHandlers(t)}
	ad := newFakeAdapter("claude")
	m, store := newStartManager(t, f, ws, ad)
	m.WorktreeRoot = filepath.Join(t.TempDir(), "worktrees")
	return &isolateEnv{m: m, store: store, herdr: f, ad: ad, root: m.WorktreeRoot, ws: ws}
}

func (e *isolateEnv) worktree(task string, r workspace.Repo) string {
	return filepath.Join(e.root, e.ws.Name, task, r.DirName())
}

func boolPtr(b bool) *bool { return &b }

func tabCreateCwd(t *testing.T, f *fakeHerdr) string {
	t.Helper()
	for _, call := range f.calls {
		if len(call) >= 2 && call[0] == "tab" && call[1] == "create" {
			i := slices.Index(call, "--cwd")
			if i < 0 || i+1 >= len(call) {
				t.Fatalf("tab create without --cwd: %q", call)
			}
			return call[i+1]
		}
	}
	t.Fatalf("no tab create call in %q", f.calls)
	return ""
}

func treeListing(t *testing.T, root string) []string {
	t.Helper()
	var list []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		list = append(list, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

type gitSnapshot struct {
	repos map[string][2]string
	tree  []string
}

func snapshotGit(t *testing.T, e *isolateEnv) gitSnapshot {
	t.Helper()
	s := gitSnapshot{repos: map[string][2]string{}, tree: treeListing(t, e.root)}
	for _, r := range e.ws.Repos {
		s.repos[r.Path] = [2]string{
			runGit(t, r.Path, "for-each-ref"),
			runGit(t, r.Path, "worktree", "list", "--porcelain"),
		}
	}
	return s
}

func TestStartIsolated_PreflightCreatesNothing(t *testing.T) {
	cases := []struct {
		name  string
		base  string
		setup func(t *testing.T, e *isolateEnv, api, web string)
		repos func(t *testing.T) (api, web string)
	}{
		{
			name: "branch already exists in repo 2",
			setup: func(t *testing.T, e *isolateEnv, api, web string) {
				runGit(t, web, "branch", "multiroot/shop/t1")
			},
		},
		{
			name: "worktree path already exists for repo 2",
			setup: func(t *testing.T, e *isolateEnv, api, web string) {
				writeFile(t, filepath.Join(e.root, "shop", "t1", "web", "leftover.txt"), "x")
			},
		},
		{
			name: "base ref exists only in repo 1",
			base: "rel",
			setup: func(t *testing.T, e *isolateEnv, api, web string) {
				runGit(t, api, "branch", "rel")
			},
		},
		{
			name: "repo 2 has no commits",
			repos: func(t *testing.T) (string, string) {
				return initRepo(t, "api"), initRepoNoCommits(t, "web")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var api, web string
			if tc.repos != nil {
				api, web = tc.repos(t)
			} else {
				api, web = initRepo(t, "api"), initRepo(t, "web")
			}
			e := newIsolateEnv(t, isolateWorkspace(false, api, web))
			if tc.setup != nil {
				tc.setup(t, e, api, web)
			}
			before := snapshotGit(t, e)
			stateBefore := loadState(t, e.store)

			_, err := e.m.Start(context.Background(), StartOpts{
				Workspace: "shop", Task: "t1", Isolate: boolPtr(true), Base: tc.base,
			})
			if err == nil || !strings.Contains(err.Error(), "web") {
				t.Fatalf("err = %v, want error naming web", err)
			}
			if after := snapshotGit(t, e); !reflect.DeepEqual(after, before) {
				t.Fatalf("repos or worktree root changed:\n got %+v\nwant %+v", after, before)
			}
			e.herdr.assertCalls(t)
			assertStateUnchanged(t, e.store, stateBefore)
		})
	}
}

func TestStartIsolated_PreflightKeepsExistingBranchSha(t *testing.T) {
	api, web := initRepo(t, "api"), initRepo(t, "web")
	runGit(t, web, "branch", "multiroot/shop/t1")
	commitFile(t, web, "later.txt", "later")
	runGit(t, web, "branch", "-f", "multiroot/shop/t1", "HEAD~1")
	want := runGit(t, web, "rev-parse", "multiroot/shop/t1")
	e := newIsolateEnv(t, isolateWorkspace(false, api, web))

	_, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: boolPtr(true)})
	if err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("err = %v, want error naming web", err)
	}
	if got := runGit(t, web, "rev-parse", "multiroot/shop/t1"); got != want {
		t.Fatalf("existing branch moved to %s, want %s", got, want)
	}
	if out := runGit(t, api, "branch", "--list", "multiroot/*"); out != "" {
		t.Fatalf("api got branches: %q", out)
	}
}

func TestStartIsolated_CreatesWorktreesPerRepo(t *testing.T) {
	api, web := initRepo(t, "api"), initRepo(t, "web")
	ws := isolateWorkspace(false, api, web)
	e := newIsolateEnv(t, ws)

	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "fix-auth", Isolate: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}

	branch := "multiroot/shop/fix-auth"
	wantDirs := make([]string, len(ws.Repos))
	wantBase := map[string]string{}
	for i, r := range ws.Repos {
		wt := e.worktree("fix-auth", r)
		wantDirs[i] = wt
		wantHead := headSHA(t, r.Path)
		wantBase[r.DirName()] = wantHead
		if !fullSHA.MatchString(wantHead) {
			t.Fatalf("test setup: head %q is not a full sha", wantHead)
		}
		if got := headSHA(t, wt); got != wantHead {
			t.Errorf("%s worktree HEAD = %s, want %s", r.DirName(), got, wantHead)
		}
		if got := runGit(t, wt, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
			t.Errorf("%s worktree branch = %q, want %q", r.DirName(), got, branch)
		}
		if got := runGit(t, r.Path, "rev-parse", branch); got != wantHead {
			t.Errorf("%s branch sha = %s, want %s", r.DirName(), got, wantHead)
		}
	}

	st := loadState(t, e.store)
	if len(st.Tasks) != 1 {
		t.Fatalf("tasks = %+v, want one", st.Tasks)
	}
	for name, got := range map[string]Task{"saved": st.Tasks[0], "returned": res.Task} {
		if !got.Isolated || got.Branch != branch {
			t.Errorf("%s task isolated=%v branch=%q, want true %q", name, got.Isolated, got.Branch, branch)
		}
		if !reflect.DeepEqual(got.Base, wantBase) {
			t.Errorf("%s task Base = %v, want %v", name, got.Base, wantBase)
		}
		if !reflect.DeepEqual(got.Dirs, wantDirs) {
			t.Errorf("%s task Dirs = %v, want %v", name, got.Dirs, wantDirs)
		}
	}
	if got := tabCreateCwd(t, e.herdr); got != wantDirs[0] {
		t.Errorf("tab create cwd = %q, want primary worktree %q", got, wantDirs[0])
	}
	if len(e.ad.specs) != 1 || !reflect.DeepEqual(e.ad.specs[0].Dirs, wantDirs) {
		t.Errorf("adapter specs = %+v, want one with Dirs %v", e.ad.specs, wantDirs)
	}
}

func TestStartIsolated_CreatesCopiedEntries(t *testing.T) {
	api, web := initRepo(t, "api"), initRepo(t, "web")
	commitFile(t, api, "tracked.txt", "committed\n")
	writeFile(t, filepath.Join(api, ".env"), "SECRET=1\n")
	writeFile(t, filepath.Join(api, "tracked.txt"), "modified in source\n")
	writeFile(t, filepath.Join(api, "run.sh"), "#!/bin/sh\necho hi\n")
	if err := os.Chmod(filepath.Join(api, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".env", filepath.Join(api, "link")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(api, "config", "a.json"), `{"a":1}`)
	writeFile(t, filepath.Join(api, "config", "sub", "b.json"), `{"b":2}`)

	ws := isolateWorkspace(false, api, web)
	ws.Repos[0].Copy = []string{".env", "tracked.txt", "run.sh", "link", "config", "missing.txt"}
	e := newIsolateEnv(t, ws)

	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	wt := e.worktree("t1", ws.Repos[0])

	for rel, want := range map[string]string{
		".env":              "SECRET=1\n",
		"tracked.txt":       "committed\n",
		"config/a.json":     `{"a":1}`,
		"config/sub/b.json": `{"b":2}`,
	} {
		got, err := os.ReadFile(filepath.Join(wt, rel))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
		} else if string(got) != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	info, err := os.Stat(filepath.Join(wt, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("run.sh mode = %v, want 0755", info.Mode().Perm())
	}
	li, err := os.Lstat(filepath.Join(wt, "link"))
	if err != nil {
		t.Fatal(err)
	}
	if li.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link mode = %v, want a symlink", li.Mode())
	} else if target, _ := os.Readlink(filepath.Join(wt, "link")); target != ".env" {
		t.Errorf("link target = %q, want .env", target)
	}
	if _, err := os.Lstat(filepath.Join(wt, "missing.txt")); !os.IsNotExist(err) {
		t.Errorf("missing.txt: err = %v, want not exist", err)
	}
}

// commitSymlink commits name as a symlink to target in repo.
func commitSymlink(t *testing.T, repo, name, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(repo, name)); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", name)
	runGit(t, repo, "commit", "-q", "-m", "add "+name)
}

func TestStartIsolated_CopyLeavesWhatTheWorktreeHas(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "victim.txt"), "outside\n")
	api := initRepo(t, "api")
	commitSymlink(t, api, ".env", filepath.Join(outside, "victim.txt"))
	commitSymlink(t, api, "config", outside)
	for _, p := range []string{".env", "config"} {
		if err := os.Remove(filepath.Join(api, p)); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(api, ".env"), "SECRET=1\n")
	writeFile(t, filepath.Join(api, "config", "victim.txt"), "from config\n")

	ws := isolateWorkspace(false, api)
	ws.Repos[0].Copy = []string{".env", "config"}
	e := newIsolateEnv(t, ws)
	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}

	if got := treeListing(t, outside); !reflect.DeepEqual(got, []string{outside, filepath.Join(outside, "victim.txt")}) {
		t.Errorf("outside directory = %q, want only victim.txt", got)
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "victim.txt")); string(got) != "outside\n" {
		t.Errorf("file outside the worktree = %q, want it untouched", got)
	}
	wt := e.worktree("t1", ws.Repos[0])
	for rel, want := range map[string]string{".env": filepath.Join(outside, "victim.txt"), "config": outside} {
		if got, err := os.Readlink(filepath.Join(wt, rel)); err != nil || got != want {
			t.Errorf("%s in the worktree = %q, %v; want the tracked symlink to %s", rel, got, err, want)
		}
	}
}

func TestStartIsolated_CopyGivesNewDirectoriesTheSourceMode(t *testing.T) {
	api := initRepo(t, "api")
	writeFile(t, filepath.Join(api, "secrets", "key"), "k\n")
	writeFile(t, filepath.Join(api, "secrets", "shared", "team"), "t\n")
	if err := os.Chmod(filepath.Join(api, "secrets", "shared"), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(api, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}

	ws := isolateWorkspace(false, api)
	ws.Repos[0].Copy = []string{"secrets"}
	e := newIsolateEnv(t, ws)
	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	wt := e.worktree("t1", ws.Repos[0])
	for rel, want := range map[string]fs.FileMode{"secrets": 0o700, "secrets/shared": 0o775} {
		if info, err := os.Stat(filepath.Join(wt, rel)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, %v; want %v", rel, info.Mode().Perm(), err, want)
		}
	}
}

func TestStartIsolated_CopyMergesIntoTrackedDirectories(t *testing.T) {
	api := initRepo(t, "api")
	commitFile(t, api, "config/app.json", "committed\n")
	writeFile(t, filepath.Join(api, "config", "app.json"), "edited in source\n")
	writeFile(t, filepath.Join(api, "config", "local.json"), "local\n")

	ws := isolateWorkspace(false, api)
	ws.Repos[0].Copy = []string{"config"}
	e := newIsolateEnv(t, ws)
	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	wt := e.worktree("t1", ws.Repos[0])
	for rel, want := range map[string]string{"config/app.json": "committed\n", "config/local.json": "local\n"} {
		if got, err := os.ReadFile(filepath.Join(wt, rel)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
}

func TestStartIsolated_BaseResolvesPerRepo(t *testing.T) {
	api, web := initRepo(t, "api"), initRepo(t, "web")
	rel := map[string]string{}
	for _, r := range []string{api, web} {
		commitFile(t, r, "release.txt", filepath.Base(r))
		runGit(t, r, "branch", "rel")
		commitFile(t, r, "after.txt", "after")
		rel[filepath.Base(r)] = runGit(t, r, "rev-parse", "rel")
		if rel[filepath.Base(r)] == headSHA(t, r) {
			t.Fatal("test setup: rel must not be HEAD")
		}
	}
	ws := isolateWorkspace(false, api, web)
	e := newIsolateEnv(t, ws)

	res, err := e.m.Start(context.Background(), StartOpts{
		Workspace: "shop", Task: "t1", Isolate: boolPtr(true), Base: "rel",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Task.Base, rel) {
		t.Errorf("Base = %v, want %v", res.Task.Base, rel)
	}
	for _, r := range ws.Repos {
		if got := headSHA(t, e.worktree("t1", r)); got != rel[r.DirName()] {
			t.Errorf("%s worktree HEAD = %s, want rel %s", r.DirName(), got, rel[r.DirName()])
		}
	}
}

func TestStart_IsolateDefaultsToWorkspaceSetting(t *testing.T) {
	cases := []struct {
		name         string
		isolate      *bool
		wantIsolated bool
	}{
		{"nil follows isolate = true", nil, true},
		{"false overrides isolate = true", boolPtr(false), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, web := initRepo(t, "api"), initRepo(t, "web")
			ws := isolateWorkspace(true, api, web)
			e := newIsolateEnv(t, ws)

			res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: tc.isolate})
			if err != nil {
				t.Fatal(err)
			}
			if res.Task.Isolated != tc.wantIsolated {
				t.Fatalf("Isolated = %v, want %v", res.Task.Isolated, tc.wantIsolated)
			}
			if got := loadState(t, e.store).Tasks[0].Isolated; got != tc.wantIsolated {
				t.Fatalf("saved Isolated = %v, want %v", got, tc.wantIsolated)
			}
			if tc.wantIsolated {
				if want := []string{e.worktree("t1", ws.Repos[0]), e.worktree("t1", ws.Repos[1])}; !reflect.DeepEqual(res.Task.Dirs, want) {
					t.Fatalf("Dirs = %v, want %v", res.Task.Dirs, want)
				}
				return
			}
			if want := []string{api, web}; !reflect.DeepEqual(res.Task.Dirs, want) {
				t.Fatalf("Dirs = %v, want %v", res.Task.Dirs, want)
			}
			if got := treeListing(t, e.root); len(got) != 0 {
				t.Fatalf("worktree root has %v, want nothing", got)
			}
			if got := tabCreateCwd(t, e.herdr); got != api {
				t.Fatalf("tab create cwd = %q, want %q", got, api)
			}
		})
	}
}

func TestStart_IsolateBaseRequiresIsolatedTask(t *testing.T) {
	cases := []struct {
		name      string
		wsIsolate bool
		isolate   *bool
	}{
		{"workspace not isolated, flag unset", false, nil},
		{"workspace isolated, flag false", true, boolPtr(false)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, web := initRepo(t, "api"), initRepo(t, "web")
			e := newIsolateEnv(t, isolateWorkspace(tc.wsIsolate, api, web))
			before := loadState(t, e.store)

			_, err := e.m.Start(context.Background(), StartOpts{
				Workspace: "shop", Task: "t1", Isolate: tc.isolate, Base: "main",
			})
			if err == nil || !strings.Contains(err.Error(), "isolated") {
				t.Fatalf("err = %v, want error containing %q", err, "isolated")
			}
			e.herdr.assertCalls(t)
			assertStateUnchanged(t, e.store, before)
			if got := treeListing(t, e.root); len(got) != 0 {
				t.Fatalf("worktree root has %v, want nothing", got)
			}
		})
	}
}
