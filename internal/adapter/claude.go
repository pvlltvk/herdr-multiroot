package adapter

import (
	"encoding/json"
	"errors"
	"path/filepath"
)

type claude struct{}

// Claude returns the adapter for Claude Code.
func Claude() Adapter { return claude{} }

func (claude) Name() string { return "claude" }

func (claude) Start(s Spec) (Launch, error) {
	if len(s.Dirs) == 0 {
		return Launch{}, errors.New("claude: no directories")
	}
	return claudeLaunch(s, nil), nil
}

func (claude) Resume(sessionID string, s Spec) (Launch, bool) {
	if sessionID == "" || len(s.Dirs) == 0 {
		return Launch{}, false
	}
	return claudeLaunch(s, []string{"--resume", sessionID}), true
}

// claudeLaunch builds the claude command with extra placed before the
// added directories.
func claudeLaunch(s Spec, extra []string) Launch {
	l := Launch{Argv: []string{"claude"}, Env: []string{"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"}}
	if s.Self != "" && s.StateDir != "" {
		// An extra settings layer adds the hook for this launch only;
		// the user's own Claude settings stay untouched.
		path := filepath.Join(s.StateDir, "claude-hooks.json")
		l.Argv = append(l.Argv, "--settings", path)
		l.Files = map[string][]byte{path: claudeHookSettings(s.Self)}
	}
	if s.Notes != "" {
		l.Argv = append(l.Argv, "--append-system-prompt-file", s.Notes)
	}
	l.Argv = append(l.Argv, extra...)
	for _, d := range s.Dirs[1:] {
		l.Argv = append(l.Argv, "--add-dir", d)
	}
	return l
}

// claudeHookSettings is a Claude settings file whose only content is a
// SessionStart hook running `<self> hook claude-session`. With no matcher it
// fires on startup, resume, /clear and compaction alike.
func claudeHookSettings(self string) []byte {
	type handler struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}
	type group struct {
		Hooks []handler `json:"hooks"`
	}
	settings := map[string]map[string][]group{
		"hooks": {"SessionStart": {{Hooks: []handler{{Type: "command", Command: ShellJoin([]string{self, "hook", "claude-session"})}}}}},
	}
	b, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		panic(err) // only strings
	}
	return append(b, '\n')
}
