package adapter

import "errors"

type claude struct{}

// Claude returns the adapter for Claude Code.
func Claude() Adapter { return claude{} }

func (claude) Name() string { return "claude" }

func (claude) Start(s Spec) (Launch, error) {
	if len(s.Dirs) == 0 {
		return Launch{}, errors.New("claude: no directories")
	}
	argv := []string{"claude"}
	if s.Notes != "" {
		argv = append(argv, "--append-system-prompt-file", s.Notes)
	}
	for _, d := range s.Dirs[1:] {
		argv = append(argv, "--add-dir", d)
	}
	return Launch{
		Argv: argv,
		Env:  []string{"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"},
	}, nil
}
