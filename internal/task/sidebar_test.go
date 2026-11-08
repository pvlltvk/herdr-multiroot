package task

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func TestReadRepoHead(t *testing.T) {
	ctx := context.Background()

	clean := initRepo(t, "clean")
	modified := initRepo(t, "modified")
	writeFile(t, filepath.Join(modified, "README.md"), "edited\n")
	untracked := initRepo(t, "untracked")
	writeFile(t, filepath.Join(untracked, "new.txt"), "new\n")
	ignored := initRepo(t, "ignored")
	commitFile(t, ignored, ".gitignore", "*.log\n")
	writeFile(t, filepath.Join(ignored, "build.log"), "noise\n")
	detached := initRepo(t, "detached")
	runGit(t, detached, "checkout", "-q", "--detach")
	short := runGit(t, detached, "rev-parse", "--short", "HEAD")
	unborn := initRepoNoCommits(t, "unborn")
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		repo workspace.Repo
		want repoHead
	}{
		{"clean", workspace.Repo{Path: clean}, repoHead{name: "clean", branch: "main"}},
		{"modified tracked file", workspace.Repo{Path: modified}, repoHead{name: "modified", branch: "main", dirty: true}},
		{"untracked file only", workspace.Repo{Path: untracked}, repoHead{name: "untracked", branch: "main", dirty: true}},
		{"ignored file only", workspace.Repo{Path: ignored}, repoHead{name: "ignored", branch: "main"}},
		{"detached HEAD", workspace.Repo{Path: detached}, repoHead{name: "detached", branch: short}},
		{"no commits yet", workspace.Repo{Path: unborn}, repoHead{name: "unborn", branch: "main"}},
		{"named repo", workspace.Repo{Path: clean, Name: "api"}, repoHead{name: "api", branch: "main"}},
		{"missing directory", workspace.Repo{Path: filepath.Join(t.TempDir(), "gone")}, repoHead{name: "gone"}},
		{"not a git repository", workspace.Repo{Path: plain}, repoHead{name: "plain"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := readRepoHead(ctx, tt.repo); got != tt.want {
				t.Errorf("readRepoHead = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func assertFits(t *testing.T, got string) {
	t.Helper()
	if n := utf8.RuneCountInString(got); n > tokenLimit {
		t.Errorf("%q is %d characters, want at most %d", got, n, tokenLimit)
	}
}

func TestReposToken(t *testing.T) {
	long := strings.Repeat("b", 90)
	tests := []struct {
		name  string
		heads []repoHead
		want  string
	}{
		{"branch and dirty marker in workspace order",
			[]repoHead{{name: "api", branch: "main", dirty: true}, {name: "web", branch: "feat/login"}},
			"api main* · web feat/login"},
		{"unknown head", []repoHead{{name: "api"}, {name: "web", branch: "main"}}, "api ? · web main"},
		{"long branch shortened from the left",
			[]repoHead{{name: "api", branch: long}},
			"api …" + strings.Repeat("b", 75)},
		{"longest branch shortened first",
			[]repoHead{{name: "api", branch: "main"}, {name: "web", branch: "feature/" + strings.Repeat("x", 70) + "-login", dirty: true}},
			"api main · web …" + strings.Repeat("x", 57) + "-login*"},
		{"names only when branches cannot shrink enough",
			[]repoHead{
				{name: "aaaaaaaaaa", branch: strings.Repeat("1", 30)}, {name: "bbbbbbbbbb", branch: strings.Repeat("2", 30), dirty: true},
				{name: "cccccccccc", branch: strings.Repeat("3", 30)}, {name: "dddddddddd", branch: strings.Repeat("4", 30)},
				{name: "eeeeeeeeee", branch: strings.Repeat("5", 30)}, {name: "ffffffffff", branch: strings.Repeat("6", 30)},
			},
			"aaaaaaaaaa · bbbbbbbbbb* · cccccccccc · dddddddddd · eeeeeeeeee · ffffffffff"},
		{"names cut when even they do not fit",
			[]repoHead{
				{name: "repository-one", branch: "main"}, {name: "repository-two", branch: "main"},
				{name: "repository-three", branch: "main"}, {name: "repository-four", branch: "main"},
				{name: "repository-five", branch: "main"},
			},
			"repository-one · repository-two · repository-three · repository-four · reposito…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := reposToken(tt.heads)
			if got != tt.want {
				t.Errorf("reposToken =\n %q\nwant\n %q", got, tt.want)
			}
			assertFits(t, got)
		})
	}
}

func TestTaskToken(t *testing.T) {
	tests := []struct {
		name string
		work []repoWork
		want string
	}{
		{"commits and uncommitted work, repos with nothing left out",
			[]repoWork{{name: "api", commits: 2, dirty: true}, {name: "web", commits: 1}, {name: "db"}},
			"api +2* · web +1"},
		{"uncommitted work without commits", []repoWork{{name: "api", dirty: true}}, "api*"},
		{"base unknown", []repoWork{{name: "api", commits: -1}}, "api +?"},
		{"worktree gone", []repoWork{{name: "api", gone: true}, {name: "web", commits: 1}}, "api gone · web +1"},
		{"nothing at all", []repoWork{{name: "api"}, {name: "web"}}, ""},
		{"names only when too long",
			[]repoWork{
				{name: "repository-one", commits: 12, dirty: true}, {name: "repository-two", commits: 3},
				{name: "repository-three", gone: true}, {name: "repository-four", commits: 1},
			},
			"repository-one* · repository-two · repository-three · repository-four"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := taskToken(tt.work)
			if got != tt.want {
				t.Errorf("taskToken =\n %q\nwant\n %q", got, tt.want)
			}
			assertFits(t, got)
		})
	}
}

// paneListJSON lists herdr panes given as "pane=tab".
func paneListJSON(t *testing.T, panes ...string) []byte {
	items := make([]map[string]any, 0, len(panes))
	for _, p := range panes {
		pane, tab, _ := strings.Cut(p, "=")
		ws, _, _ := strings.Cut(pane, ":")
		items = append(items, map[string]any{"pane_id": pane, "tab_id": tab, "workspace_id": ws})
	}
	return listJSON(t, "panes", items)
}

func sidebarHandlers(t *testing.T, f *fakeHerdr, workspaces, panes []byte) {
	t.Helper()
	f.handlers = map[string]herdrHandler{
		"workspace list":            replyWith(workspaces),
		"pane list":                 replyWith(panes),
		"workspace report-metadata": replyWith(nil),
		"pane report-metadata":      replyWith(nil),
	}
	f.calls = nil
}

func reportCalls(f *fakeHerdr) [][]string {
	var calls [][]string
	for _, c := range f.calls {
		if len(c) >= 2 && c[1] == "report-metadata" {
			calls = append(calls, c)
		}
	}
	return calls
}

func assertReports(t *testing.T, f *fakeHerdr, want ...[]string) {
	t.Helper()
	if got := reportCalls(f); !reflect.DeepEqual(got, want) && (len(got) > 0 || len(want) > 0) {
		t.Fatalf("reports =\n %q\nwant\n %q", got, want)
	}
}

var sidebarSeq = strconv.FormatInt(startNow.UnixMilli(), 10)

func reposReport(ws, value string) []string {
	return []string{"workspace", "report-metadata", ws, "--source", "multiroot", "--seq", sidebarSeq, "--token", "repos=" + value}
}

func taskReport(pane, value string) []string {
	if value == "" {
		return []string{"pane", "report-metadata", pane, "--source", "multiroot", "--seq", sidebarSeq, "--clear-token", "task"}
	}
	return []string{"pane", "report-metadata", pane, "--source", "multiroot", "--seq", sidebarSeq, "--token", "task=" + value}
}

// newSidebarEnv starts isolated task fix-auth (tab w1:t2, pane w1:p2) in
// workspace shop (w1) and fakes a herdr where both are open.
func newSidebarEnv(t *testing.T, ws workspace.Workspace) *isolateEnv {
	t.Helper()
	e := newFinishEnv(t, ws)
	sidebarHandlers(t, e.herdr, workspaceListJSON(t, "w1=shop"), paneListJSON(t, "w1:p1=w1:t1", "w1:p2=w1:t2"))
	return e
}

func (e *isolateEnv) refresh(t *testing.T, herdrWorkspaceID string) {
	t.Helper()
	if err := e.m.RefreshSidebar(context.Background(), herdrWorkspaceID); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshSidebar_ReportsReposAndTaskWork(t *testing.T) {
	e := newSidebarEnv(t, isolateWorkspace(false, initRepo(t, "api"), initRepo(t, "web")))
	commitN(t, e.wt(0), 2)
	writeFile(t, filepath.Join(e.wt(0), "draft.txt"), "wip\n")
	commitN(t, e.wt(1), 1)
	writeFile(t, filepath.Join(e.ws.Repos[1].Path, "notes.txt"), "x\n")

	e.refresh(t, "")

	assertReports(t, e.herdr,
		reposReport("w1", "api main · web main*"),
		taskReport("w1:p2", "api +2* · web +1"),
	)
}

func TestRefreshSidebar_TaskWorkCountsWhatFinishWouldRefuse(t *testing.T) {
	e := copyEnv(t)
	sidebarHandlers(t, e.herdr, workspaceListJSON(t, "w1=shop"), paneListJSON(t, "w1:p2=w1:t2"))
	writeFile(t, filepath.Join(e.wt(0), ".env"), "SECRET=2\n")
	runGit(t, e.wt(1), "checkout", "-q", "--detach")
	commitFile(t, e.wt(1), "detached.txt", "x\n")

	e.refresh(t, "")

	assertReports(t, e.herdr,
		reposReport("w1", "api main* · web main"),
		taskReport("w1:p2", "api* · web*"),
	)
}

func TestRefreshSidebar_UnchangedCopiesAreNotWork(t *testing.T) {
	e := copyEnv(t)
	sidebarHandlers(t, e.herdr, workspaceListJSON(t, "w1=shop"), paneListJSON(t, "w1:p2=w1:t2"))

	e.refresh(t, "")

	assertReports(t, e.herdr,
		reposReport("w1", "api main* · web main"),
		taskReport("w1:p2", ""),
	)
}

func TestRefreshSidebar_UnknownBaseAndMissingWorktree(t *testing.T) {
	e := newSidebarEnv(t, isolateWorkspace(false, initRepo(t, "api"), initRepo(t, "web")))
	err := e.store.Update(func(st *State) error {
		st.Tasks[0].Base["api"] = strings.Repeat("0", 40)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(e.wt(1)); err != nil {
		t.Fatal(err)
	}

	e.refresh(t, "")

	assertReports(t, e.herdr,
		reposReport("w1", "api main · web main"),
		taskReport("w1:p2", "api +? · web gone"),
	)
}

func TestRefreshSidebar_SkipsSharedTasksAndClosedTabs(t *testing.T) {
	e := newIsolateEnv(t, isolateWorkspace(false, initRepo(t, "api")))
	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "shared"}); err != nil {
		t.Fatal(err)
	}
	isolated := statusTask("shop", "gone-tab", "w1", "w1:t7", "w1:p7")
	isolated.Isolated, isolated.Branch, isolated.Dirs = true, "multiroot/shop/gone-tab", []string{filepath.Join(t.TempDir(), "api")}
	seedTasks(t, e.store, isolated)
	sidebarHandlers(t, e.herdr, workspaceListJSON(t, "w1=shop"), paneListJSON(t, "w1:p2=w1:t2"))

	e.refresh(t, "")

	assertReports(t, e.herdr, reposReport("w1", "api main"))
}

// twoWorkspaceSidebar has shop (w1) and blog (w2) stored, with no tasks.
func twoWorkspaceSidebar(t *testing.T, listed ...string) (*Manager, *fakeHerdr) {
	t.Helper()
	f := &fakeHerdr{}
	m, store := newOpenManager(t, f, isolateWorkspace(false, initRepo(t, "api")))
	m.Now = func() time.Time { return startNow }
	m.Workspaces = mapWorkspaces{
		"shop": isolateWorkspace(false, initRepo(t, "api")),
		"blog": workspace.Workspace{Name: "blog", Repos: []workspace.Repo{{Path: initRepo(t, "site")}}},
	}
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		st.Workspaces["blog"] = WorkspaceState{HerdrWorkspaceID: "w2"}
		st.Workspaces["removed"] = WorkspaceState{HerdrWorkspaceID: "w3"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sidebarHandlers(t, f, workspaceListJSON(t, listed...), paneListJSON(t))
	return m, f
}

func TestRefreshSidebar_Scope(t *testing.T) {
	tests := []struct {
		name   string
		listed []string
		scope  string
		want   [][]string
	}{
		{"all open workspaces", []string{"w1=shop", "w2=blog", "w3=removed"}, "",
			[][]string{reposReport("w2", "site main"), reposReport("w1", "api main")}},
		{"one workspace", []string{"w1=shop", "w2=blog"}, "w2",
			[][]string{reposReport("w2", "site main")}},
		{"a herdr workspace that is not multiroot's", []string{"w1=shop", "w2=blog", "w9=scratch"}, "w9", nil},
		{"not open in herdr", []string{"w2=blog"}, "",
			[][]string{reposReport("w2", "site main")}},
		{"id reused by another workspace", []string{"w1=scratch", "w2=blog"}, "w1", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, f := twoWorkspaceSidebar(t, tt.listed...)
			if err := m.RefreshSidebar(context.Background(), tt.scope); err != nil {
				t.Fatal(err)
			}
			assertReports(t, f, tt.want...)
		})
	}
}

func TestRefreshSidebar_SeqFollowsTheClock(t *testing.T) {
	m, f := twoWorkspaceSidebar(t, "w1=shop")
	later := startNow.Add(1500 * time.Millisecond)
	m.Now = func() time.Time { return later }

	if err := m.RefreshSidebar(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	calls := reportCalls(f)
	if len(calls) != 1 || calls[0][6] != strconv.FormatInt(later.UnixMilli(), 10) {
		t.Fatalf("reports = %q, want one with --seq %d", calls, later.UnixMilli())
	}
}

func TestRefreshSidebar_OneFailureDoesNotStopTheRest(t *testing.T) {
	m, f := twoWorkspaceSidebar(t, "w1=shop", "w2=blog")
	f.handlers["workspace report-metadata"] = func(args []string) ([]byte, error) {
		if args[2] == "w2" {
			return failWith([]byte(`{"error":{"code":"boom","message":"report failed"}}`))(args)
		}
		return nil, nil
	}

	err := m.RefreshSidebar(context.Background(), "")

	if err == nil || !strings.Contains(err.Error(), "blog") || !strings.Contains(err.Error(), "report failed") {
		t.Fatalf("err = %v, want the blog workspace's report error", err)
	}
	assertReports(t, f, reposReport("w2", "site main"), reposReport("w1", "api main"))
}

// withSidebar lets f answer the sidebar refresh, failing every report when
// fail is set.
func withSidebar(t *testing.T, f *fakeHerdr, fail bool) {
	t.Helper()
	f.handlers["pane list"] = replyWith(paneListJSON(t))
	report := replyWith(nil)
	if fail {
		report = failWith([]byte(`{"error":{"code":"boom","message":"report failed"}}`))
	}
	f.handlers["workspace report-metadata"] = report
	f.handlers["pane report-metadata"] = report
}

func assertRepoReported(t *testing.T, f *fakeHerdr, ws string) {
	t.Helper()
	calls := reportCalls(f)
	if len(calls) != 1 || calls[0][0] != "workspace" || calls[0][2] != ws || calls[0][len(calls[0])-1] != "repos=shop ? · shop-api ?" {
		t.Fatalf("reports = %q, want one repos report on %s", calls, ws)
	}
}

func TestOwnCommandsRefreshTheSidebar(t *testing.T) {
	commands := []struct {
		name string
		run  func(t *testing.T, fail bool) *fakeHerdr
	}{
		{"open", func(t *testing.T, fail bool) *fakeHerdr {
			f := &fakeHerdr{handlers: createHandlers(t)}
			withSidebar(t, f, fail)
			m, _ := newOpenManager(t, f, shopWorkspace())
			m.Sidebar = true
			if id, err := m.Open(context.Background(), "shop"); err != nil || id != "w1" {
				t.Fatalf("Open = %q, %v; want w1, nil", id, err)
			}
			return f
		}},
		{"start", func(t *testing.T, fail bool) *fakeHerdr {
			f := &fakeHerdr{handlers: startHandlers(t)}
			withSidebar(t, f, fail)
			m, _ := newStartManager(t, f, shopWorkspace(), newFakeAdapter("claude"))
			m.Sidebar = true
			res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "fix-auth"})
			if err != nil || res.Task.Name != "fix-auth" || len(res.Warnings) != 0 {
				t.Fatalf("Start = %+v, %v; want the task, no warnings", res, err)
			}
			return f
		}},
		{"finish", func(t *testing.T, fail bool) *fakeHerdr {
			f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), nil)
			withSidebar(t, f, fail)
			m, _ := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
			m.Sidebar = true
			if res, err := m.Finish(context.Background(), "shop", "fix-auth", false); err != nil || len(res.Notes) != 0 {
				t.Fatalf("Finish = %+v, %v; want no notes, nil", res, err)
			}
			return f
		}},
	}
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			assertRepoReported(t, c.run(t, false), "w1")
		})
		t.Run(c.name+" ignores a failed refresh", func(t *testing.T) {
			assertRepoReported(t, c.run(t, true), "w1")
		})
	}
}

func TestOwnCommandsLeaveTheSidebarAloneByDefault(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	withSidebar(t, f, false)
	m, _ := newOpenManager(t, f, shopWorkspace())
	if _, err := m.Open(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	assertReports(t, f)
}
