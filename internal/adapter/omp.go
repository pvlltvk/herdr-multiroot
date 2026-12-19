package adapter

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ompMinimum is the oldest omp release multiroot is verified with. --session-id
// (19.4.2) starts a session under the given id or reopens it, from any
// directory; -e, which loads the extension for one run, was verified on
// 19.5.1, so the two are used together or not at all.
var ompMinimum = [3]int{19, 5, 1}

type omp struct {
	newID func() string
	// tested reports whether the installed omp takes --session-id and -e, asking
	// `omp --version` once.
	tested func() (bool, string)
}

// NewOmp returns the adapter for omp. version returns the output of
// `omp --version`, newID a new lowercase UUID for a session.
func NewOmp(version func() (string, error), newID func() string) Adapter {
	return omp{
		newID: newID,
		tested: sync.OnceValues(func() (bool, string) {
			out, err := version()
			if err != nil {
				return false, fmt.Sprintf("omp --version failed (%v)", err)
			}
			v, ok := strings.CutPrefix(strings.TrimSpace(out), "omp/")
			if !ok || !ompSupported(v) {
				return false, fmt.Sprintf("omp --version printed %q", strings.TrimSpace(out))
			}
			return true, "omp " + v
		}),
	}
}

func (omp) Name() string { return "omp" }

func (o omp) Start(s Spec) (Launch, error) {
	if len(s.Dirs) == 0 {
		return Launch{}, errors.New("omp: no directories")
	}
	l := Launch{Argv: []string{"omp"}}
	ok, detail := o.tested()
	if ok {
		l = withExtension(l, s)
	}
	if s.NotesText != "" {
		l.Argv = append(l.Argv, "--append-system-prompt", s.NotesText)
	}
	if ok {
		l.SessionID = o.newID()
		l.Argv = append(l.Argv, "--session-id", l.SessionID)
	} else {
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"%s; the task starts without resume and needs omp %s or newer", detail, ompMinVersion()))
	}
	return withAddDirs(l, s), nil
}

// Resume sends the notes again: omp does not keep them with the session.
func (o omp) Resume(sessionID string, s Spec) (Launch, bool) {
	if o.NoResumeReason(sessionID, s) != "" {
		return Launch{}, false
	}
	l := withExtension(Launch{Argv: []string{"omp"}}, s)
	l.Argv = append(l.Argv, "--session-id", sessionID)
	if s.NotesText != "" {
		l.Argv = append(l.Argv, "--append-system-prompt", s.NotesText)
	}
	return withAddDirs(l, s), true
}

func (o omp) NoResumeReason(sessionID string, s Spec) string {
	if sessionID == "" {
		return "no session id"
	}
	if len(s.Dirs) == 0 {
		return "no directories"
	}
	if ok, detail := o.tested(); !ok {
		return fmt.Sprintf("%s; resuming needs omp %s or newer", detail, ompMinVersion())
	}
	return ""
}

// withExtension adds the extension that reports omp's state to multiroot.
// It is written for this launch only; nothing goes into omp's own config.
func withExtension(l Launch, s Spec) Launch {
	if s.Self == "" || s.StateDir == "" {
		return l
	}
	path := filepath.Join(s.StateDir, "omp-hook.ts")
	l.Argv = append(l.Argv, "-e", path)
	l.Files = map[string][]byte{path: ompExtension(s.Self)}
	return l
}

func withAddDirs(l Launch, s Spec) Launch {
	for _, d := range s.Dirs[1:] {
		l.Argv = append(l.Argv, "--add-dir", d)
	}
	return l
}

func ompMinVersion() string {
	return fmt.Sprintf("%d.%d.%d", ompMinimum[0], ompMinimum[1], ompMinimum[2])
}

// ompSupported reports whether version, as `omp --version` prints it
// after "omp/", is at least ompMinimum; a pre-release suffix is ignored.
func ompSupported(version string) bool {
	version, _, _ = strings.Cut(version, "-")
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return false
		}
		if n != ompMinimum[i] {
			return n > ompMinimum[i]
		}
	}
	return true
}

// newOmpID returns a random version 4 UUID in lowercase, the form omp
// accepts for --session-id.
func newOmpID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// ompVersion runs the omp on PATH, as the task's pane will.
func ompVersion() (string, error) {
	return ompVersionWithRetry(runOmpVersion, 500*time.Millisecond)
}

// ompVersionWithRetry retries a failed run once, since the result is kept
// for the whole process and a transient failure would otherwise cost every
// task its session id.
func ompVersionWithRetry(run func() (string, error), wait time.Duration) (string, error) {
	out, err := run()
	if err != nil {
		time.Sleep(wait)
		out, err = run()
	}
	return out, err
}

func runOmpVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "omp", "--version").Output()
	if err != nil {
		return "", fmt.Errorf("omp --version: %w", err)
	}
	return string(out), nil
}
