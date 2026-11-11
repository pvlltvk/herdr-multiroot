package adapter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// codexTestedRelease is the Codex release whose hook trust key and hash
// codexHookConfig reproduces (see codexhook.go).
const codexTestedRelease = "0.167."

type codex struct {
	userInstructions func() (string, error)
	// tested reports whether the installed Codex is a tested release,
	// asking `codex --version` once.
	tested func() (bool, string)
}

// NewCodex returns the adapter for Codex. version returns the output of
// `codex --version`, userInstructions the developer_instructions of the
// user's Codex config ("" when it sets none).
func NewCodex(version, userInstructions func() (string, error)) Adapter {
	return codex{
		userInstructions: userInstructions,
		tested: sync.OnceValues(func() (bool, string) {
			out, err := version()
			if err != nil {
				return false, fmt.Sprintf("codex --version failed (%v)", err)
			}
			fields := strings.Fields(out)
			if len(fields) == 0 {
				return false, "codex --version printed nothing"
			}
			v := fields[len(fields)-1]
			return strings.HasPrefix(v, codexTestedRelease), "codex " + v
		}),
	}
}

func (codex) Name() string { return "codex" }

func (c codex) Start(s Spec) (Launch, error) {
	if len(s.Dirs) == 0 {
		return Launch{}, errors.New("codex: no directories")
	}
	l := Launch{Argv: []string{"codex"}}
	if s.NotesText != "" {
		// A -c value replaces the user's own developer_instructions, so
		// they come first.
		user, err := c.userInstructions()
		if err != nil {
			return Launch{}, fmt.Errorf("codex: %w", err)
		}
		text := s.NotesText
		if user != "" {
			text = user + "\n\n" + text
		}
		l.Argv = append(l.Argv, "-c", "developer_instructions="+tomlString(text))
	}
	if hook, ok := sessionHookOption(s); ok {
		if tested, version := c.tested(); tested {
			l.Argv = append(l.Argv, "-c", hook)
		} else {
			l.Warnings = append(l.Warnings, fmt.Sprintf(
				"%s is not a release multiroot was tested with (%sx); the task starts without its session hook and cannot be resumed", version, codexTestedRelease))
		}
	}
	for _, d := range s.Dirs[1:] {
		l.Argv = append(l.Argv, "--add-dir", d)
	}
	return l, nil
}

// Resume leaves the notes out: Codex keeps the developer instructions of
// the session it resumes.
func (c codex) Resume(sessionID string, s Spec) (Launch, bool) {
	if sessionID == "" || len(s.Dirs) == 0 {
		return Launch{}, false
	}
	if tested, _ := c.tested(); !tested {
		return Launch{}, false
	}
	l := Launch{Argv: []string{"codex", "resume", sessionID, "-C", s.Dirs[0]}}
	for _, d := range s.Dirs[1:] {
		l.Argv = append(l.Argv, "--add-dir", d)
	}
	if hook, ok := sessionHookOption(s); ok {
		l.Argv = append(l.Argv, "-c", hook)
	}
	return l, true
}

func sessionHookOption(s Spec) (string, bool) {
	if s.Self == "" || s.StateDir == "" {
		return "", false
	}
	return codexHookConfig(ShellJoin([]string{s.Self, "hook", "codex-session"})), true
}

// codexVersion runs the codex on PATH, as the task's pane will.
func codexVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "codex", "--version").Output()
	if err != nil {
		return "", fmt.Errorf("codex --version: %w", err)
	}
	return string(out), nil
}

// codexUserInstructions reads developer_instructions from the user's Codex
// config, which multiroot never writes.
func codexUserInstructions() (string, error) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(h, ".codex")
	}
	path := filepath.Join(home, "config.toml")
	var config struct {
		DeveloperInstructions string `toml:"developer_instructions"`
	}
	if _, err := toml.DecodeFile(path, &config); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("read developer_instructions from %s: %w", path, err)
	}
	return config.DeveloperInstructions, nil
}
