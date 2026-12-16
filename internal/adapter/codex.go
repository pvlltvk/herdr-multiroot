package adapter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// codexHookMinor is the first Codex 0.x release whose hook trust key and hash
// codexHookConfig reproduces (see codexhook.go). Later releases get the hook
// too: the key and hash were unchanged through 0.169.
const codexHookMinor = 167

type codex struct {
	userInstructions func() (string, error)
	// tested reports whether the installed Codex takes the session hook,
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
			return codexTakesHook(v), "codex " + v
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
				"%s is older than 0.%d or not a release version; the task starts without its session hook and cannot be resumed", version, codexHookMinor))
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
	if c.NoResumeReason(sessionID, s) != "" {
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

func (c codex) NoResumeReason(sessionID string, s Spec) string {
	if sessionID == "" {
		return "no session id"
	}
	if len(s.Dirs) == 0 {
		return "no directories"
	}
	if tested, detail := c.tested(); !tested {
		return fmt.Sprintf("%s; resuming needs codex 0.%d or newer", detail, codexHookMinor)
	}
	return ""
}

// codexTakesHook reports whether version, as `codex --version` prints it, is
// 0.167 or newer; a pre-release suffix on the patch is ignored.
func codexTakesHook(version string) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return major > 0 || minor >= codexHookMinor
}

func sessionHookOption(s Spec) (string, bool) {
	if s.Self == "" || s.StateDir == "" {
		return "", false
	}
	return codexHookConfig(ShellJoin([]string{s.Self, "hook", "codex-session"})), true
}

// codexVersion runs the codex on PATH, as the task's pane will.
// A failed run is retried once, since the result is kept for the whole process
// and a transient failure would otherwise cost every task its hook.
func codexVersion() (string, error) {
	out, err := runCodexVersion()
	if err != nil {
		time.Sleep(500 * time.Millisecond)
		out, err = runCodexVersion()
	}
	return out, err
}

func runCodexVersion() (string, error) {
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
