package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const goodBody = "### Added\n\n- Workspaces of git repos\n- One agent per task\n\n### Fixed\n\n- Finish keeps the caller tab for last"

func changelog(sections ...string) string {
	return "# Changelog\n\nAll notable changes to this project are documented here.\n\n" + strings.Join(sections, "\n")
}

func goodChangelog() string {
	return changelog(
		"## [Unreleased]\n\n- Not shipped yet\n",
		"## [0.2.0] - 2026-12-01\n\n- Next release body\n",
		"## [0.1.0-rc.1] - 2026-11-20\n\n- Release candidate body\n",
		"## [0.1.0] - 2026-11-29\n\n"+goodBody+"\n",
		"## [0.0.9] - 2026-11-01\n\n- Older release body\n",
	)
}

type checkRepo struct {
	manifest string
	root     string
	log      string
}

func goodRepo() checkRepo {
	return checkRepo{manifest: "0.1.0", root: "0.1.0", log: goodChangelog()}
}

func (c checkRepo) init(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "herdr-plugin.toml"),
		"id = \"multiroot\"\nversion = \""+c.manifest+"\"\nmin_herdr_version = \"0.9.1\"\n")
	writeFile(t, filepath.Join(dir, "cmd", "multiroot", "root.go"),
		"package main\n\nconst version = \""+c.root+"\"\n\nfunc newRootCmd() {}\n")
	writeFile(t, filepath.Join(dir, "CHANGELOG.md"), c.log)
	hostGit(t, dir, "init", "-q")
	hostGit(t, dir, "add", ".")
	hostGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func setMain(t *testing.T, dir, rev string) {
	t.Helper()
	hostGit(t, dir, "update-ref", "refs/remotes/origin/main", rev)
}

func runReleaseCheck(t *testing.T, dir string, args ...string) runResult {
	t.Helper()
	script := mustAbs(t, "release-check.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("scripts/release-check.sh does not exist: %v", err)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	return run(t, dir, isolatedEnv(t, os.Getenv("PATH")), sh, append([]string{script}, args...)...)
}

func notesPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "notes.md")
}

func wantFailure(t *testing.T, res runResult, notes string, mentions ...string) {
	t.Helper()
	if res.exit == 0 {
		t.Errorf("exit 0, want failure; stderr:\n%s", res.stderr)
	}
	if !containsAnyFold(res.stderr, mentions...) {
		t.Errorf("stderr mentions none of %q:\n%s", mentions, res.stderr)
	}
	if got := readFileOrEmpty(t, notes); strings.TrimSpace(got) != "" {
		t.Errorf("notes written on failure: %q", got)
	}
}

func wantNotes(t *testing.T, res runResult, notes, body string) {
	t.Helper()
	if res.exit != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", res.exit, res.stderr)
	}
	got := readFileOrEmpty(t, notes)
	if got != body && got != body+"\n" {
		t.Errorf("notes %q, want %q", got, body)
	}
}

func TestReleaseCheck_WritesSectionBody_WhenTagIsGoodAndOnMain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		tag  func(t *testing.T, dir string)
	}{
		{"lightweight tag", func(t *testing.T, dir string) {
			t.Helper()
			hostGit(t, dir, "tag", "v0.1.0")
		}},
		{"annotated tag", func(t *testing.T, dir string) {
			t.Helper()
			hostGit(t, dir, "tag", "-a", "-m", "v0.1.0", "v0.1.0")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := goodRepo().init(t)
			tt.tag(t, dir)
			setMain(t, dir, "HEAD")
			notes := notesPath(t)
			res := runReleaseCheck(t, dir, "v0.1.0", notes)
			wantNotes(t, res, notes, goodBody)
		})
	}
}

func TestReleaseCheck_AcceptsTagBehindMain(t *testing.T) {
	t.Parallel()
	dir := goodRepo().init(t)
	hostGit(t, dir, "tag", "-a", "-m", "v0.1.0", "v0.1.0")
	hostGit(t, dir, "commit", "-q", "--allow-empty", "-m", "later")
	setMain(t, dir, "HEAD")
	notes := notesPath(t)
	wantNotes(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, goodBody)
}

func TestReleaseCheck_ExcludesNeighbouringSections(t *testing.T) {
	t.Parallel()
	dir := goodRepo().init(t)
	hostGit(t, dir, "tag", "v0.1.0")
	setMain(t, dir, "HEAD")
	notes := notesPath(t)
	res := runReleaseCheck(t, dir, "v0.1.0", notes)
	if res.exit != 0 {
		t.Fatalf("exit %d; stderr:\n%s", res.exit, res.stderr)
	}
	got := readFileOrEmpty(t, notes)
	for _, leaked := range []string{"## [", "Next release body", "Release candidate body", "Older release body", "Not shipped yet"} {
		if strings.Contains(got, leaked) {
			t.Errorf("notes contain %q:\n%s", leaked, got)
		}
	}
}

func TestReleaseCheck_RejectsTagThatIsNotVersion(t *testing.T) {
	t.Parallel()
	log := changelog("## [0.1.1] - 2026-12-01\n\n- Other\n", "## [0.1.0] - 2026-11-29\n\n"+goodBody+"\n", "## [0.0.9] - 2026-11-01\n\n- Older\n")
	tests := []struct{ name, tag string }{
		{"higher patch", "v0.1.1"},
		{"missing v", "0.1.0"},
		{"lower version", "v0.0.9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := goodRepo()
			repo.log = log
			dir := repo.init(t)
			hostGit(t, dir, "tag", tt.tag)
			setMain(t, dir, "HEAD")
			notes := notesPath(t)
			wantFailure(t, runReleaseCheck(t, dir, tt.tag, notes), notes, "tag")
		})
	}
}

func TestReleaseCheck_RejectsRootGoVersionThatDiffers(t *testing.T) {
	t.Parallel()
	repo := goodRepo()
	repo.root = "0.1.1"
	dir := repo.init(t)
	hostGit(t, dir, "tag", "v0.1.0")
	setMain(t, dir, "HEAD")
	notes := notesPath(t)
	wantFailure(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, "root.go")
}

func TestReleaseCheck_RejectsChangelogWithoutUsableSection(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, log string }{
		{"no section for the version", changelog("## [0.0.9] - 2026-11-01\n\n- Older\n")},
		{"only an unreleased section", changelog("## [Unreleased]\n\n- Pending\n")},
		{"only a prerelease section", changelog("## [0.1.0-rc.1] - 2026-11-20\n\n- Candidate\n")},
		{"empty section before another", changelog("## [0.1.0] - 2026-11-29\n\n## [0.0.9] - 2026-11-01\n\n- Older\n")},
		{"blank section before another", changelog("## [0.1.0] - 2026-11-29\n\n   \n\n## [0.0.9] - 2026-11-01\n\n- Older\n")},
		{"empty last section", changelog("## [0.1.0] - 2026-11-29\n")},
		{"no CHANGELOG file", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := goodRepo()
			repo.log = tt.log
			dir := repo.init(t)
			if tt.log == "" {
				if err := os.Remove(filepath.Join(dir, "CHANGELOG.md")); err != nil {
					t.Fatal(err)
				}
			}
			hostGit(t, dir, "tag", "v0.1.0")
			setMain(t, dir, "HEAD")
			notes := notesPath(t)
			wantFailure(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, "CHANGELOG")
		})
	}
}

func TestReleaseCheck_RejectsCommitNotOnMain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"main is behind the tag", func(t *testing.T, dir string) {
			t.Helper()
			setMain(t, dir, "HEAD")
			hostGit(t, dir, "commit", "-q", "--allow-empty", "-m", "feature")
			hostGit(t, dir, "tag", "-a", "-m", "v0.1.0", "v0.1.0")
		}},
		{"tag is on a side branch", func(t *testing.T, dir string) {
			t.Helper()
			setMain(t, dir, "HEAD")
			hostGit(t, dir, "checkout", "-q", "-b", "side")
			hostGit(t, dir, "commit", "-q", "--allow-empty", "-m", "side")
			hostGit(t, dir, "tag", "v0.1.0")
			hostGit(t, dir, "checkout", "-q", "-")
			hostGit(t, dir, "commit", "-q", "--allow-empty", "-m", "main moves")
			setMain(t, dir, "HEAD")
		}},
		{"there is no origin/main", func(t *testing.T, dir string) {
			t.Helper()
			hostGit(t, dir, "tag", "v0.1.0")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := goodRepo().init(t)
			tt.setup(t, dir)
			notes := notesPath(t)
			wantFailure(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, "main")
		})
	}
}

func TestReleaseCheck_NoBranchSkipsMainCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"commit is not on main", func(t *testing.T, dir string) {
			t.Helper()
			setMain(t, dir, "HEAD")
			hostGit(t, dir, "commit", "-q", "--allow-empty", "-m", "feature")
			hostGit(t, dir, "tag", "v0.1.0")
		}},
		{"there is no origin/main", func(t *testing.T, dir string) {
			t.Helper()
			hostGit(t, dir, "tag", "v0.1.0")
		}},
		{"the tag does not exist yet", func(_ *testing.T, _ string) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := goodRepo().init(t)
			tt.setup(t, dir)
			notes := notesPath(t)
			wantNotes(t, runReleaseCheck(t, dir, "--no-branch", "v0.1.0", notes), notes, goodBody)
		})
	}
}

func TestReleaseCheck_NoBranchStillChecksVersionsAndChangelog(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		tag      string
		edit     func(r *checkRepo)
		mentions string
	}{
		{"tag differs", "v0.1.1", func(r *checkRepo) {}, "tag"},
		{"root.go differs", "v0.1.0", func(r *checkRepo) { r.root = "0.1.1" }, "root.go"},
		{"section is missing", "v0.1.0", func(r *checkRepo) { r.log = changelog("## [0.0.9] - 2026-11-01\n\n- Older\n") }, "CHANGELOG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := goodRepo()
			tt.edit(&repo)
			dir := repo.init(t)
			notes := notesPath(t)
			wantFailure(t, runReleaseCheck(t, dir, "--no-branch", tt.tag, notes), notes, tt.mentions)
		})
	}
}
