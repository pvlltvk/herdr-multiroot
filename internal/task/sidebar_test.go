package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
