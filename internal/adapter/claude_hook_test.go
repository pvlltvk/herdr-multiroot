package adapter

import (
	"encoding/json"
	"reflect"
	"testing"
)

func hookSpec() Spec {
	return Spec{
		TaskID:   "t1",
		Dirs:     []string{"/w/a", "/w/b"},
		Notes:    "/w/NOTES.md",
		Self:     "/opt/my bin/multiroot",
		StateDir: "/s",
	}
}

type claudeSettings struct {
	Hooks map[string][]struct {
		Matcher *string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func assertClaudeHookFile(t *testing.T, files map[string][]byte) {
	t.Helper()
	if len(files) != 1 {
		t.Fatalf("Files = %q, want only /s/claude-hooks.json", files)
	}
	content, ok := files["/s/claude-hooks.json"]
	if !ok {
		t.Fatalf("Files = %q, want /s/claude-hooks.json", files)
	}
	var got claudeSettings
	if err := json.Unmarshal(content, &got); err != nil {
		t.Fatalf("hooks file %q is not JSON: %v", content, err)
	}
	groups := got.Hooks["SessionStart"]
	if len(got.Hooks) != 1 || len(groups) != 1 || groups[0].Matcher != nil || len(groups[0].Hooks) != 1 {
		t.Fatalf("hooks = %s, want one SessionStart group without a matcher and with one handler", content)
	}
	h := groups[0].Hooks[0]
	if want := "'/opt/my bin/multiroot' hook claude-session"; h.Type != "command" || h.Command != want {
		t.Errorf("handler = %+v, want type command, command %q", h, want)
	}
}

func TestClaudeStart_WithSessionHook(t *testing.T) {
	got, err := Claude().Start(hookSpec())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"claude", "--settings", "/s/claude-hooks.json", "--append-system-prompt-file", "/w/NOTES.md", "--add-dir", "/w/b"}
	if !reflect.DeepEqual(got.Argv, want) {
		t.Fatalf("Argv = %q, want %q", got.Argv, want)
	}
	assertClaudeHookFile(t, got.Files)
}

func TestClaudeStart_WithoutSelfHasNoHook(t *testing.T) {
	for _, s := range []Spec{
		{TaskID: "t1", Dirs: []string{"/w/a"}, StateDir: "/s"},
		{TaskID: "t1", Dirs: []string{"/w/a"}, Self: "/bin/multiroot"},
	} {
		got, err := Claude().Start(s)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Argv, []string{"claude"}) || len(got.Files) != 0 {
			t.Errorf("Start(%+v) = %+v, want plain claude and no files", s, got)
		}
	}
}

func TestClaudeResume(t *testing.T) {
	got, ok := Claude().Resume("0b1e-77", hookSpec())
	if !ok {
		t.Fatal("Resume ok = false, want true")
	}
	want := []string{"claude", "--settings", "/s/claude-hooks.json", "--append-system-prompt-file", "/w/NOTES.md", "--resume", "0b1e-77", "--add-dir", "/w/b"}
	if !reflect.DeepEqual(got.Argv, want) {
		t.Fatalf("Argv = %q, want %q", got.Argv, want)
	}
	if wantEnv := []string{"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"}; !reflect.DeepEqual(got.Env, wantEnv) {
		t.Errorf("Env = %q, want %q", got.Env, wantEnv)
	}
	assertClaudeHookFile(t, got.Files)
}

func TestClaudeResume_NeedsASessionAndDirs(t *testing.T) {
	if l, ok := Claude().Resume("", hookSpec()); ok {
		t.Errorf("Resume with no session = %+v, true; want ok false", l)
	}
	s := hookSpec()
	s.Dirs = nil
	if l, ok := Claude().Resume("0b1e-77", s); ok {
		t.Errorf("Resume with no dirs = %+v, true; want ok false", l)
	}
}
