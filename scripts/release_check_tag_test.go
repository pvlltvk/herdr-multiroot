package scripts

import (
	"strings"
	"testing"
)

func TestReleaseCheck_ReadsTheTaggedCommitNotTheWorkTree(t *testing.T) {
	t.Parallel()
	dir := goodRepo().init(t)
	hostGit(t, dir, "tag", "-a", "-m", "v0.1.0", "v0.1.0")
	setMain(t, dir, "HEAD")
	writeFile(t, dir+"/herdr-plugin.toml", "id = \"multiroot\"\nversion = \"0.2.0\"\n")
	writeFile(t, dir+"/cmd/multiroot/root.go", "package main\n\nconst version = \"0.2.0\"\n")
	writeFile(t, dir+"/CHANGELOG.md", changelog("## [0.2.0] - 2026-12-01\n\n- Next\n"))
	notes := notesPath(t)
	wantNotes(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, goodBody)
}

func TestReleaseCheck_RejectsTaggedCommitWithBadFilesEvenIfWorkTreeIsGood(t *testing.T) {
	t.Parallel()
	repo := goodRepo()
	repo.root = "0.0.9"
	dir := repo.init(t)
	hostGit(t, dir, "tag", "v0.1.0")
	setMain(t, dir, "HEAD")
	writeFile(t, dir+"/cmd/multiroot/root.go", "package main\n\nconst version = \"0.1.0\"\n")
	notes := notesPath(t)
	wantFailure(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, "root.go")
}

func TestReleaseCheck_NoBranchReadsTheWorkTree(t *testing.T) {
	t.Parallel()
	dir := goodRepo().init(t)
	hostGit(t, dir, "tag", "v0.1.0")
	writeFile(t, dir+"/CHANGELOG.md", changelog("## [0.1.0] - 2026-11-29\n\n- Edited since the tag\n"))
	notes := notesPath(t)
	wantNotes(t, runReleaseCheck(t, dir, "--no-branch", "v0.1.0", notes), notes, "- Edited since the tag")
}

func TestReleaseCheck_RejectsBranchNamedLikeTheTag(t *testing.T) {
	t.Parallel()
	dir := goodRepo().init(t)
	hostGit(t, dir, "branch", "v0.1.0")
	setMain(t, dir, "HEAD")
	notes := notesPath(t)
	wantFailure(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, "tag")
}

func TestReleaseCheck_RejectsMalformedManifestVersion(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"0.1.0/x", "0.1", "0.1.0 x", "1.2.3-", "a.b.c", "0.1.0;id", "1.2.3.4"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			repo := goodRepo()
			repo.manifest, repo.root = version, version
			dir := repo.init(t)
			notes := notesPath(t)
			wantFailure(t, runReleaseCheck(t, dir, "--no-branch", "v"+version, notes), notes, "version")
		})
	}
}

func TestReleaseCheck_RejectsDuplicateVersionHeading(t *testing.T) {
	t.Parallel()
	repo := goodRepo()
	repo.log = changelog(
		"## [0.1.0] - 2026-11-29\n\n- First body\n",
		"## [0.1.0] - 2026-11-30\n\n- Second body\n",
	)
	dir := repo.init(t)
	hostGit(t, dir, "tag", "v0.1.0")
	setMain(t, dir, "HEAD")
	notes := notesPath(t)
	wantFailure(t, runReleaseCheck(t, dir, "v0.1.0", notes), notes, "CHANGELOG")
}

func TestReleaseCheck_SectionEndsAtAnyNextHeading(t *testing.T) {
	t.Parallel()
	repo := goodRepo()
	repo.log = changelog(
		"## [0.1.0] - 2026-11-29\n\n- Body line\n",
		"## [Unreleased]\n\n- Pending\n",
		"[0.1.0]: https://example.invalid/0.1.0\n",
	)
	dir := repo.init(t)
	notes := notesPath(t)
	res := runReleaseCheck(t, dir, "--no-branch", "v0.1.0", notes)
	wantNotes(t, res, notes, "- Body line")
	if strings.Contains(readFileOrEmpty(t, notes), "Pending") {
		t.Errorf("notes leaked the next section")
	}
}
