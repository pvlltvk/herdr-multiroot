package adapter

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const testCodexVersion = "codex-cli 0.167.0"

type codexFakes struct {
	versionCalls int
	version      string
	versionErr   error
	userText     string
	userErr      error
}

func (f *codexFakes) adapter() Adapter {
	return NewCodex(
		func() (string, error) { f.versionCalls++; return f.version, f.versionErr },
		func() (string, error) { return f.userText, f.userErr },
	)
}

func newCodexFakes() *codexFakes { return &codexFakes{version: testCodexVersion} }

func codexSpec() Spec {
	return Spec{TaskID: "t1", Dirs: []string{"/w/a", "/w/b", "/w/c"}}
}

func codexHookSpec() Spec {
	s := codexSpec()
	s.Self, s.StateDir = "/opt/my bin/multiroot", "/s"
	return s
}

func codexHook(self string) string {
	return codexHookConfig(ShellJoin([]string{self, "hook", "codex-session"}))
}

func assertArgv(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Argv = %q, want %q", got, want)
	}
}

func TestCodexName(t *testing.T) {
	if got := newCodexFakes().adapter().Name(); got != "codex" {
		t.Fatalf("Name() = %q, want codex", got)
	}
}

func TestCodexStart_NoNotesNoHook(t *testing.T) {
	got, err := newCodexFakes().adapter().Start(codexSpec())
	if err != nil {
		t.Fatal(err)
	}
	assertArgv(t, got.Argv, []string{"codex", "--add-dir", "/w/b", "--add-dir", "/w/c"})
	if len(got.Env) != 0 || len(got.Files) != 0 || len(got.Warnings) != 0 {
		t.Errorf("Launch = %+v, want no Env, Files or Warnings", got)
	}
}

func TestCodexStart_SingleDir(t *testing.T) {
	s := codexSpec()
	s.Dirs = s.Dirs[:1]
	got, err := newCodexFakes().adapter().Start(s)
	if err != nil {
		t.Fatal(err)
	}
	assertArgv(t, got.Argv, []string{"codex"})
}

func TestCodexStart_NotesBecomeDeveloperInstructions(t *testing.T) {
	s := codexSpec()
	s.Notes, s.NotesText = "/w/NOTES.md", "use go 1.25"
	got, err := newCodexFakes().adapter().Start(s)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"codex", "-c", "developer_instructions=" + tomlString("use go 1.25"), "--add-dir", "/w/b", "--add-dir", "/w/c"}
	assertArgv(t, got.Argv, want)
	for _, a := range got.Argv {
		if strings.Contains(a, "/w/NOTES.md") {
			t.Errorf("notes path leaked into Argv: %q", got.Argv)
		}
	}
}

func TestCodexStart_NotesFollowUserInstructions(t *testing.T) {
	f := newCodexFakes()
	f.userText = "be terse"
	s := codexSpec()
	s.NotesText = "use go 1.25"
	got, err := f.adapter().Start(s)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"codex", "-c", "developer_instructions=" + tomlString("be terse\n\nuse go 1.25"), "--add-dir", "/w/b", "--add-dir", "/w/c"}
	assertArgv(t, got.Argv, want)
}

func TestCodexStart_UserInstructionsAloneAreNotRepeated(t *testing.T) {
	f := newCodexFakes()
	f.userText = "be terse"
	got, err := f.adapter().Start(codexSpec())
	if err != nil {
		t.Fatal(err)
	}
	assertArgv(t, got.Argv, []string{"codex", "--add-dir", "/w/b", "--add-dir", "/w/c"})
}

func TestCodexStart_NotesWithApostropheAndNewlineAreEscaped(t *testing.T) {
	s := codexSpec()
	s.NotesText = "don't\nstop"
	got, err := newCodexFakes().adapter().Start(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Argv) < 3 {
		t.Fatalf("Argv = %q, want a developer_instructions option", got.Argv)
	}
	word := got.Argv[2]
	if want := "developer_instructions=" + tomlString("don't\nstop"); word != want {
		t.Fatalf("value = %q, want %q", word, want)
	}
	if strings.ContainsAny(word, "'\n") || !strings.Contains(word, `\u0027`) || !strings.Contains(word, `\u000A`) {
		t.Errorf("value = %q, want apostrophe and newline escaped as \\uXXXX", word)
	}
}

func TestCodexStart_WithSessionHook(t *testing.T) {
	got, err := newCodexFakes().adapter().Start(codexHookSpec())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"codex", "-c", codexHook("/opt/my bin/multiroot"), "--add-dir", "/w/b", "--add-dir", "/w/c"}
	assertArgv(t, got.Argv, want)
	if len(got.Env) != 0 || len(got.Files) != 0 || len(got.Warnings) != 0 {
		t.Errorf("Launch = %+v, want no Env, Files or Warnings", got)
	}
}

func TestCodexStart_NotesAndHookOrder(t *testing.T) {
	s := codexHookSpec()
	s.NotesText = "n"
	got, err := newCodexFakes().adapter().Start(s)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"codex", "-c", "developer_instructions=" + tomlString("n"), "-c", codexHook("/opt/my bin/multiroot"),
		"--add-dir", "/w/b", "--add-dir", "/w/c",
	}
	assertArgv(t, got.Argv, want)
}

func TestCodexStart_WithoutSelfOrStateDirHasNoHook(t *testing.T) {
	for _, s := range []Spec{
		{TaskID: "t1", Dirs: []string{"/w/a"}, StateDir: "/s"},
		{TaskID: "t1", Dirs: []string{"/w/a"}, Self: "/bin/multiroot"},
	} {
		got, err := newCodexFakes().adapter().Start(s)
		if err != nil {
			t.Fatal(err)
		}
		assertArgv(t, got.Argv, []string{"codex"})
	}
}

func TestCodexStart_0167AndNewerHaveHook(t *testing.T) {
	for _, v := range []string{
		"codex-cli 0.167.0", "codex-cli 0.167.9\n", "codex-cli 0.167.12", "codex-cli 0.169.0",
		"codex-cli 0.1000.0", "codex-cli 1.0.0", "codex-cli 1.167.0", "codex-cli 0.170.0-alpha.2",
	} {
		f := newCodexFakes()
		f.version = v
		got, err := f.adapter().Start(codexHookSpec())
		if err != nil {
			t.Fatal(err)
		}
		if !slicesContain(got.Argv, codexHook("/opt/my bin/multiroot")) || len(got.Warnings) != 0 {
			t.Errorf("version %q: Launch = %+v, want the hook and no warnings", v, got)
		}
	}
}

func slicesContain(s []string, v string) bool {
	return slices.Contains(s, v)
}

func TestCodexStart_OlderOrUnreadableVersionHasNoHookAndWarns(t *testing.T) {
	for _, v := range []string{"codex-cli 0.166.4", "codex-cli 0.16.0", "codex-cli 0.99.9", "codex-cli dev", "codex-cli 0.x.1"} {
		f := newCodexFakes()
		f.version = v
		a := f.adapter()
		got, err := a.Start(codexHookSpec())
		if err != nil {
			t.Fatalf("version %q: %v", v, err)
		}
		assertArgv(t, got.Argv, []string{"codex", "--add-dir", "/w/b", "--add-dir", "/w/c"})
		if len(got.Warnings) != 1 {
			t.Fatalf("version %q: Warnings = %q, want exactly one", v, got.Warnings)
		}
		ver := strings.TrimPrefix(v, "codex-cli ")
		if w := got.Warnings[0]; !strings.Contains(w, ver) || !strings.Contains(w, "resum") {
			t.Errorf("warning = %q, want it to name %s and say the task cannot be resumed", w, ver)
		}
		if _, ok := a.Resume("sess-1", codexHookSpec()); ok {
			t.Errorf("version %q: Resume ok = true, want false", v)
		}
	}
}

func TestCodexStart_VersionErrorStartsWithoutHookAndWarns(t *testing.T) {
	f := newCodexFakes()
	f.versionErr = errors.New("codex: command not found")
	a := f.adapter()
	got, err := a.Start(codexHookSpec())
	if err != nil {
		t.Fatalf("Start: %v, want success without the hook", err)
	}
	assertArgv(t, got.Argv, []string{"codex", "--add-dir", "/w/b", "--add-dir", "/w/c"})
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "resum") {
		t.Errorf("Warnings = %q, want one saying the task cannot be resumed", got.Warnings)
	}
	if _, ok := a.Resume("sess-1", codexHookSpec()); ok {
		t.Error("Resume ok = true after a version error, want false")
	}
}

func TestCodexStart_AsksVersionOncePerAdapter(t *testing.T) {
	f := newCodexFakes()
	a := f.adapter()
	for range 3 {
		if _, err := a.Start(codexHookSpec()); err != nil {
			t.Fatal(err)
		}
		a.Resume("sess-1", codexHookSpec())
	}
	if f.versionCalls != 1 {
		t.Fatalf("version called %d times, want 1", f.versionCalls)
	}
}

func TestCodexStart_AsksVersionOnceWhenItFails(t *testing.T) {
	f := newCodexFakes()
	f.versionErr = errors.New("boom")
	a := f.adapter()
	for range 3 {
		if _, err := a.Start(codexHookSpec()); err != nil {
			t.Fatal(err)
		}
		a.Resume("sess-1", codexHookSpec())
	}
	if f.versionCalls != 1 {
		t.Fatalf("version called %d times, want 1", f.versionCalls)
	}
}

func TestCodexStart_UserInstructionsErrorIsError(t *testing.T) {
	f := newCodexFakes()
	f.userErr = errors.New("config.toml: invalid")
	s := codexSpec()
	s.NotesText = "n"
	if _, err := f.adapter().Start(s); err == nil {
		t.Fatal("Start: want error when the user's instructions cannot be read")
	}
}

func TestCodexStart_EmptyDirsIsError(t *testing.T) {
	for _, dirs := range [][]string{nil, {}} {
		if _, err := newCodexFakes().adapter().Start(Spec{TaskID: "t1", Dirs: dirs}); err == nil {
			t.Fatalf("Start with Dirs=%#v: want error, got nil", dirs)
		}
	}
}

func TestCodexResume(t *testing.T) {
	got, ok := newCodexFakes().adapter().Resume("0b1e-77", codexHookSpec())
	if !ok {
		t.Fatal("Resume ok = false, want true")
	}
	want := []string{
		"codex", "resume", "0b1e-77", "-C", "/w/a", "--add-dir", "/w/b", "--add-dir", "/w/c",
		"-c", codexHook("/opt/my bin/multiroot"),
	}
	assertArgv(t, got.Argv, want)
	if len(got.Env) != 0 || len(got.Files) != 0 {
		t.Errorf("Launch = %+v, want no Env or Files", got)
	}
}

func TestCodexResume_WithoutSelfHasNoHook(t *testing.T) {
	got, ok := newCodexFakes().adapter().Resume("0b1e-77", codexSpec())
	if !ok {
		t.Fatal("Resume ok = false, want true")
	}
	assertArgv(t, got.Argv, []string{"codex", "resume", "0b1e-77", "-C", "/w/a", "--add-dir", "/w/b", "--add-dir", "/w/c"})
}

func TestCodexResume_DoesNotRepeatNotes(t *testing.T) {
	f := newCodexFakes()
	f.userText = "be terse"
	s := codexHookSpec()
	s.Notes, s.NotesText = "/w/NOTES.md", "use go 1.25"
	got, ok := f.adapter().Resume("0b1e-77", s)
	if !ok {
		t.Fatal("Resume ok = false, want true")
	}
	for _, a := range got.Argv {
		if strings.Contains(a, "developer_instructions") || strings.Contains(a, "use go 1.25") {
			t.Fatalf("Argv = %q, want no developer_instructions on resume", got.Argv)
		}
	}
	want := []string{
		"codex", "resume", "0b1e-77", "-C", "/w/a", "--add-dir", "/w/b", "--add-dir", "/w/c",
		"-c", codexHook("/opt/my bin/multiroot"),
	}
	assertArgv(t, got.Argv, want)
}

func TestCodexResume_NotOkWithoutIDOrDirs(t *testing.T) {
	a := newCodexFakes().adapter()
	if _, ok := a.Resume("", codexHookSpec()); ok {
		t.Error("Resume with an empty id: ok = true, want false")
	}
	for _, dirs := range [][]string{nil, {}} {
		s := codexHookSpec()
		s.Dirs = dirs
		if _, ok := a.Resume("0b1e-77", s); ok {
			t.Errorf("Resume with Dirs=%#v: ok = true, want false", dirs)
		}
	}
}

func TestCodexNoResumeReason(t *testing.T) {
	tests := []struct {
		name       string
		version    string
		versionErr error
		id         string
		dirs       []string
		want       string
	}{
		{"version check failed", "", errors.New("codex --version: signal: killed"), "s1", []string{"/w/a"}, "codex --version failed (codex --version: signal: killed)"},
		{"too old", "codex-cli 0.166.4", nil, "s1", []string{"/w/a"}, "codex 0.166.4"},
		{"no session id", "codex-cli 0.167.0", nil, "", []string{"/w/a"}, "no session id"},
		{"no dirs", "codex-cli 0.167.0", nil, "s1", nil, "no directories"},
		{"can resume", "codex-cli 0.167.0", nil, "s1", []string{"/w/a"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCodexFakes()
			f.version, f.versionErr = tt.version, tt.versionErr
			s := codexHookSpec()
			s.Dirs = tt.dirs
			a := f.adapter()
			got := a.(ResumeExplainer).NoResumeReason(tt.id, s)
			if !strings.Contains(got, tt.want) || (tt.want == "") != (got == "") {
				t.Errorf("NoResumeReason = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}
