package adapter

import (
	"reflect"
	"testing"
)

func TestBuiltin_HasClaudeCodexAndOmp(t *testing.T) {
	got := Builtin()
	if len(got) != 3 {
		t.Fatalf("Builtin() has %d adapters, want claude, codex and omp", len(got))
	}
	for _, name := range []string{"claude", "codex", "omp"} {
		a, ok := got[name]
		if !ok {
			t.Fatalf("Builtin() has no %s adapter", name)
		}
		if a.Name() != name {
			t.Fatalf("Builtin()[%q].Name() = %q", name, a.Name())
		}
	}
}

func TestClaudeStart(t *testing.T) {
	tests := []struct {
		name string
		spec Spec
		argv []string
	}{
		{
			name: "notes and two extra dirs",
			spec: Spec{TaskID: "t1", Dirs: []string{"/w/a", "/w/b", "/w/c"}, Notes: "/w/NOTES.md"},
			argv: []string{"claude", "--append-system-prompt-file", "/w/NOTES.md", "--add-dir", "/w/b", "--add-dir", "/w/c"},
		},
		{
			name: "no notes",
			spec: Spec{TaskID: "t1", Dirs: []string{"/w/a", "/w/b", "/w/c"}},
			argv: []string{"claude", "--add-dir", "/w/b", "--add-dir", "/w/c"},
		},
		{
			name: "single dir",
			spec: Spec{TaskID: "t1", Dirs: []string{"/w/a"}, Notes: "/w/NOTES.md"},
			argv: []string{"claude", "--append-system-prompt-file", "/w/NOTES.md"},
		},
		{
			name: "single dir without notes",
			spec: Spec{TaskID: "t1", Dirs: []string{"/w/a"}},
			argv: []string{"claude"},
		},
		{
			name: "dirs with spaces stay single elements",
			spec: Spec{TaskID: "t1", Dirs: []string{"/w/my repo", "/w/other repo"}, Notes: "/w/my notes/NOTES.md"},
			argv: []string{"claude", "--append-system-prompt-file", "/w/my notes/NOTES.md", "--add-dir", "/w/other repo"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Claude().Start(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Argv, tt.argv) {
				t.Fatalf("Argv = %q, want %q", got.Argv, tt.argv)
			}
		})
	}
}

func TestClaudeStart_Env(t *testing.T) {
	got, err := Claude().Start(Spec{TaskID: "t1", Dirs: []string{"/w/a"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"}
	if !reflect.DeepEqual(got.Env, want) {
		t.Fatalf("Env = %q, want %q", got.Env, want)
	}
}

func TestClaudeStart_TaskIDNotInArgv(t *testing.T) {
	got, err := Claude().Start(Spec{TaskID: "unique-task-id", Dirs: []string{"/w/a", "/w/b"}, Notes: "/w/N.md"})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range got.Argv {
		if a == "unique-task-id" {
			t.Fatalf("TaskID leaked into Argv: %q", got.Argv)
		}
	}
}

func TestClaudeStart_EmptyDirsIsError(t *testing.T) {
	for _, dirs := range [][]string{nil, {}} {
		if _, err := Claude().Start(Spec{TaskID: "t1", Dirs: dirs}); err == nil {
			t.Fatalf("Start with Dirs=%#v: want error, got nil", dirs)
		}
	}
}
