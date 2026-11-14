package herdr

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// herdr's limits for a resume command (verified on 0.9.5).
const (
	maxResumeArgs  = 64
	maxResumeBytes = 8 << 10
)

// ErrResumeArgv is returned for a resume command herdr would reject.
var ErrResumeArgv = errors.New("resume command not accepted by herdr")

// Version is a herdr release, without its pre-release suffix.
type Version struct{ Major, Minor, Patch int }

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// AtLeast reports whether v is min or newer.
func (v Version) AtLeast(minimum Version) bool {
	if v.Major != minimum.Major {
		return v.Major > minimum.Major
	}
	if v.Minor != minimum.Minor {
		return v.Minor > minimum.Minor
	}
	return v.Patch >= minimum.Patch
}

// Version asks the herdr binary for its version.
func (c *Client) Version(ctx context.Context) (Version, error) {
	out, err := c.run(ctx, "--version")
	if err != nil {
		return Version{}, err
	}
	v, err := parseVersion(string(out))
	if err != nil {
		return Version{}, fmt.Errorf("herdr --version: %w", err)
	}
	return v, nil
}

func parseVersion(out string) (Version, error) {
	name, rest, _ := strings.Cut(strings.TrimSpace(out), " ")
	core, _, _ := strings.Cut(rest, "-")
	parts := strings.Split(core, ".")
	if name != "herdr" || len(parts) != 3 {
		return Version{}, fmt.Errorf("unexpected output %q", out)
	}
	var n [3]int
	for i, p := range parts {
		var err error
		if n[i], err = strconv.Atoi(p); err != nil {
			return Version{}, fmt.Errorf("unexpected output %q", out)
		}
	}
	return Version{n[0], n[1], n[2]}, nil
}

// AgentReport is what a reporter tells herdr about the agent in a pane.
// Resume, when set, is the command herdr runs in the pane after a restart.
type AgentReport struct {
	Source    string
	Agent     string
	State     string // idle, working, blocked or unknown
	Seq       int64  // must grow with every report from Source
	SessionID string
	Resume    []string
}

// ReportAgent claims the pane for r.Source and reports its agent. herdr
// 0.9.1 rejects a report with a resume command.
func (c *Client) ReportAgent(ctx context.Context, paneID string, r AgentReport) error {
	args := []string{
		"pane", "report-agent", paneID,
		"--source", r.Source, "--agent", r.Agent, "--state", r.State,
		"--seq", strconv.FormatInt(r.Seq, 10),
	}
	if r.SessionID != "" {
		args = append(args, "--agent-session-id", r.SessionID)
	}
	if len(r.Resume) > 0 {
		args = append(append(args, "--"), r.Resume...)
	}
	return c.call(ctx, nil, args...)
}

// CheckResumeArgv reports whether herdr accepts argv as a resume command:
// the first word a plain command name, no apostrophes or control
// characters, at most 64 words and 8 KiB, each word counted with its
// terminating NUL.
func CheckResumeArgv(argv []string) error {
	if len(argv) == 0 || argv[0] == "" || strings.ContainsFunc(argv[0], func(r rune) bool { return r == '/' || unicode.IsSpace(r) }) {
		return fmt.Errorf("%w: it must start with a plain command name", ErrResumeArgv)
	}
	if len(argv) > maxResumeArgs {
		return fmt.Errorf("%w: %d words, at most %d", ErrResumeArgv, len(argv), maxResumeArgs)
	}
	size := 0
	for i, a := range argv {
		if strings.ContainsFunc(a, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }) {
			// The word may hold a secret; name only where it is.
			where := fmt.Sprintf("word %d", i+1)
			if k, _, ok := strings.Cut(a, "="); ok && k != "" && !strings.ContainsFunc(k, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }) {
				where += " (" + k + "=…)"
			}
			return fmt.Errorf("%w: %s has an apostrophe or a control character", ErrResumeArgv, where)
		}
		size += len(a) + 1
	}
	if size > maxResumeBytes {
		return fmt.Errorf("%w: %d bytes, at most %d", ErrResumeArgv, size, maxResumeBytes)
	}
	return nil
}
