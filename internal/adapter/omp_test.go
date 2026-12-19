package adapter

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

const testOmpID = "11111111-2222-4333-8444-555555555555"

type ompFakes struct {
	versionCalls int
	version      string
	versionErr   error
}

func (f *ompFakes) adapter() Adapter {
	return NewOmp(
		func() (string, error) { f.versionCalls++; return f.version, f.versionErr },
		func() string { return testOmpID },
	)
}

func newOmpFakes() *ompFakes { return &ompFakes{version: "omp/19.7.0\n"} }

func ompSpec() Spec {
	return Spec{TaskID: "t1", Dirs: []string{"/w/a", "/w/b", "/w/c"}}
}

func ompHookSpec() Spec {
	s := ompSpec()
	s.Self, s.StateDir = "/opt/my bin/multiroot", "/s"
	return s
}

func TestOmpName(t *testing.T) {
	if got := newOmpFakes().adapter().Name(); got != "omp" {
		t.Fatalf("Name() = %q, want omp", got)
	}
}

func TestOmpStart(t *testing.T) {
	withNotes := ompSpec()
	withNotes.Notes, withNotes.NotesText = "/w/NOTES.md", "line one\nline two"
	single := ompSpec()
	single.Dirs = single.Dirs[:1]
	tests := []struct {
		name string
		spec Spec
		argv []string
	}{
		{"extra dirs", ompSpec(), []string{"omp", "--session-id", testOmpID, "--add-dir", "/w/b", "--add-dir", "/w/c"}},
		{"notes text, not the path", withNotes, []string{"omp", "--append-system-prompt", "line one\nline two", "--session-id", testOmpID, "--add-dir", "/w/b", "--add-dir", "/w/c"}},
		{"single dir", single, []string{"omp", "--session-id", testOmpID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newOmpFakes().adapter().Start(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			assertArgv(t, got.Argv, tt.argv)
			if got.SessionID != testOmpID {
				t.Errorf("SessionID = %q, want %q", got.SessionID, testOmpID)
			}
			if len(got.Env) != 0 || len(got.Files) != 0 || len(got.Warnings) != 0 {
				t.Errorf("Launch = %+v, want no Env, Files or Warnings", got)
			}
		})
	}
}

func TestOmpStart_LoadsTheExtension(t *testing.T) {
	got, err := newOmpFakes().adapter().Start(ompHookSpec())
	if err != nil {
		t.Fatal(err)
	}
	assertArgv(t, got.Argv, []string{"omp", "-e", "/s/omp-hook.ts", "--session-id", testOmpID, "--add-dir", "/w/b", "--add-dir", "/w/c"})
	assertOmpExtension(t, got.Files)
}

func assertOmpExtension(t *testing.T, files map[string][]byte) {
	t.Helper()
	if len(files) != 1 {
		t.Fatalf("Files = %q, want only /s/omp-hook.ts", files)
	}
	content, ok := files["/s/omp-hook.ts"]
	if !ok {
		t.Fatalf("Files = %q, want /s/omp-hook.ts", files)
	}
	for _, want := range []string{
		`const self = "/opt/my bin/multiroot";`,
		`spawn(self, ["hook", "omp", state, id]`,
		`pi.on("session_start"`, `pi.on("session_switch"`, `pi.on("agent_start"`, `pi.on("agent_end"`,
		`pi.on("tool_approval_requested"`, `pi.on("tool_approval_resolved"`,
	} {
		if !strings.Contains(string(content), want) {
			t.Errorf("extension lacks %q:\n%s", want, content)
		}
	}
}

func TestOmpStart_QuotesTheBinaryPathAsAJSString(t *testing.T) {
	s := ompHookSpec()
	s.Self = "/opt/a\"b\\c/multiroot"
	got, err := newOmpFakes().adapter().Start(s)
	if err != nil {
		t.Fatal(err)
	}
	if want := `const self = "/opt/a\"b\\c/multiroot";`; !strings.Contains(string(got.Files["/s/omp-hook.ts"]), want) {
		t.Errorf("extension lacks %q:\n%s", want, got.Files["/s/omp-hook.ts"])
	}
}

func TestOmpStart_NoDirs(t *testing.T) {
	if _, err := newOmpFakes().adapter().Start(Spec{TaskID: "t1"}); err == nil {
		t.Fatal("Start without directories succeeded")
	}
}

func TestOmpStart_OldOrUnreadableVersionHasNoSessionID(t *testing.T) {
	tests := []struct {
		name    string
		version string
		err     error
	}{
		{"older", "omp/19.5.0\n", nil},
		{"before --session-id", "omp/19.4.1\n", nil},
		{"older major", "omp/18.9.9", nil},
		{"unparsable", "something else", nil},
		{"empty", "", nil},
		{"exec failure", "", errors.New("not found")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newOmpFakes()
			f.version, f.versionErr = tt.version, tt.err
			got, err := f.adapter().Start(ompHookSpec())
			if err != nil {
				t.Fatal(err)
			}
			assertArgv(t, got.Argv, []string{"omp", "--add-dir", "/w/b", "--add-dir", "/w/c"})
			if len(got.Files) != 0 {
				t.Errorf("Files = %q, want none without the extension", got.Files)
			}
			if got.SessionID != "" {
				t.Errorf("SessionID = %q, want none", got.SessionID)
			}
			if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "omp 19.5.1 or newer") {
				t.Errorf("Warnings = %q, want one naming omp 19.5.1", got.Warnings)
			}
		})
	}
}

func TestOmpVersionParsing(t *testing.T) {
	for v, want := range map[string]bool{
		"omp/19.5.1":        true,
		"omp/19.5.1-beta.1": true,
		"omp/19.5.0":        false,
		"omp/19.4.2":        false,
		"omp/19.7.0":        true,
		"omp/20.0.0":        true,
		"omp/19.3.9":        false,
		"omp/19.4":          false,
		"omp/x.y.z":         false,
		"19.7.0":            false,
	} {
		f := newOmpFakes()
		f.version = v
		got, _ := f.adapter().Start(ompSpec())
		if has := got.SessionID != ""; has != want {
			t.Errorf("version %q: session id set = %v, want %v", v, has, want)
		}
	}
}

func TestOmpResume(t *testing.T) {
	withNotes := ompSpec()
	withNotes.Notes, withNotes.NotesText = "/w/NOTES.md", "use go 1.25"
	tests := []struct {
		name string
		spec Spec
		argv []string
	}{
		{"extra dirs", ompSpec(), []string{"omp", "--session-id", "sess-1", "--add-dir", "/w/b", "--add-dir", "/w/c"}},
		{"notes are sent again", withNotes, []string{"omp", "--session-id", "sess-1", "--append-system-prompt", "use go 1.25", "--add-dir", "/w/b", "--add-dir", "/w/c"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := newOmpFakes().adapter().Resume("sess-1", tt.spec)
			if !ok {
				t.Fatal("Resume = false")
			}
			assertArgv(t, got.Argv, tt.argv)
			if got.SessionID != "" {
				t.Errorf("SessionID = %q, want none", got.SessionID)
			}
		})
	}
}

func TestOmpResume_LoadsTheExtension(t *testing.T) {
	got, ok := newOmpFakes().adapter().Resume("sess-1", ompHookSpec())
	if !ok {
		t.Fatal("Resume = false")
	}
	assertArgv(t, got.Argv, []string{"omp", "-e", "/s/omp-hook.ts", "--session-id", "sess-1", "--add-dir", "/w/b", "--add-dir", "/w/c"})
	assertOmpExtension(t, got.Files)
}

func TestOmpResume_Refused(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		spec    Spec
		version string
		err     error
		reason  string
	}{
		{"no id", "", ompSpec(), "omp/19.7.0", nil, "no session id"},
		{"no dirs", "s", Spec{}, "omp/19.7.0", nil, "no directories"},
		{"old omp", "s", ompSpec(), "omp/19.5.0", nil, "omp 19.5.1 or newer"},
		{"unreadable", "s", ompSpec(), "", errors.New("not found"), "omp 19.5.1 or newer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newOmpFakes()
			f.version, f.versionErr = tt.version, tt.err
			a := f.adapter()
			if _, ok := a.Resume(tt.id, tt.spec); ok {
				t.Fatal("Resume = true")
			}
			reason := a.(ResumeExplainer).NoResumeReason(tt.id, tt.spec)
			if !strings.Contains(reason, tt.reason) {
				t.Errorf("NoResumeReason = %q, want it to contain %q", reason, tt.reason)
			}
		})
	}
}

func TestOmpResume_NoReasonWhenResumable(t *testing.T) {
	if got := newOmpFakes().adapter().(ResumeExplainer).NoResumeReason("s", ompSpec()); got != "" {
		t.Fatalf("NoResumeReason = %q, want none", got)
	}
}

func TestOmpVersionIsAskedOnce(t *testing.T) {
	f := newOmpFakes()
	a := f.adapter()
	_, _ = a.Start(ompSpec())
	_, _ = a.Resume("s", ompSpec())
	_ = a.(ResumeExplainer).NoResumeReason("s", ompSpec())
	if f.versionCalls != 1 {
		t.Fatalf("version asked %d times, want 1", f.versionCalls)
	}
}

func TestNewOmpID(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	a, b := newOmpID(), newOmpID()
	if !re.MatchString(a) || a == b {
		t.Fatalf("ids %q and %q: want distinct lowercase v4 uuids", a, b)
	}
}

func TestOmpVersionRetriesOnce(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name      string
		results   []error
		wantCalls int
		wantErr   bool
	}{
		{"first run works", []error{nil}, 1, false},
		{"second run works", []error{boom, nil}, 2, false},
		{"both fail", []error{boom, boom, nil}, 2, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			_, err := ompVersionWithRetry(func() (string, error) {
				calls++
				return "omp/19.7.0", tt.results[calls-1]
			}, 0)
			if calls != tt.wantCalls || (err != nil) != tt.wantErr {
				t.Fatalf("calls = %d, err = %v; want %d calls, error %v", calls, err, tt.wantCalls, tt.wantErr)
			}
		})
	}
}
