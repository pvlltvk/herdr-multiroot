package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

const (
	maxHookPayload = 1 << 20
	maxHookLog     = 1 << 20
)

// hookReportDelay is a variable so tests can skip the wait.
var hookReportDelay = time.Second

func newHookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "hook",
		Short:  "Commands that agents' hooks run",
		Hidden: true,
		Args:   cobra.NoArgs,
	}
	cmd.AddCommand(newSessionHookCmd("claude"), newSessionHookCmd("codex"), newOmpHookCmd(), newHookWorkerCmd(), newRelaunchCmd())
	return cmd
}

// newSessionHookCmd is the agent's SessionStart hook. The agent waits for
// it and may show its output or exit code, so it only hands the payload to
// a detached worker and always exits 0 without output; problems go to the
// hook log.
func newSessionHookCmd(agent string) *cobra.Command {
	return &cobra.Command{
		Use:  agent + "-session",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return nil
			}
			log, err := openHookLog(a.tasks.Dir())
			if err != nil {
				return nil
			}
			defer func() { _ = log.Close() }()
			if err := spawnSessionWorker(cmd.Context(), agent, cmd.InOrStdin(), log); err != nil {
				logHookf(log, "%s-session: %v", agent, err)
			}
			return nil
		},
	}
}

func spawnSessionWorker(ctx context.Context, agent string, stdin io.Reader, log *os.File) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookPayload+1))
	if err != nil {
		return fmt.Errorf("read payload: %w", err)
	}
	if len(data) > maxHookPayload {
		return fmt.Errorf("payload is over %d bytes", maxHookPayload)
	}
	var payload struct {
		SessionID      string `json:"session_id"`
		Cwd            string `json:"cwd"`
		TranscriptPath string `json:"transcript_path"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("parse payload: %w", err)
	}
	taskID, paneID := os.Getenv("MULTIROOT_TASK_ID"), os.Getenv("HERDR_PANE_ID")
	switch {
	case taskID == "":
		return errors.New("MULTIROOT_TASK_ID is not set")
	case paneID == "":
		return errors.New("HERDR_PANE_ID is not set")
	case payload.SessionID == "":
		return errors.New("payload has no session_id")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// The worker waits for the ops lock, which start holds while the
	// agent's first hook runs; in its own session, and with a context that
	// is never cancelled, it outlives this hook.
	worker := exec.CommandContext(context.WithoutCancel(ctx), self, "hook", "worker", //nolint:gosec // our own binary; payload values are argv words, no shell
		"--agent="+agent, "--task="+taskID, "--pane="+paneID, "--session="+payload.SessionID,
		"--cwd="+payload.Cwd, "--transcript="+payload.TranscriptPath)
	worker.Stdout, worker.Stderr = log, log
	worker.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := worker.Start(); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}
	return worker.Process.Release()
}

// newOmpHookCmd is what omp's extension spawns on its events: it reports the
// agent's state and session, and registers the resume command, which herdr
// keeps only when it comes from a running omp. The extension does not wait
// for it, so problems go to the hook log. An idle report is the one that is
// logged: it comes once per turn, where a failure would otherwise repeat on
// every state change.
func newOmpHookCmd() *cobra.Command {
	return &cobra.Command{
		Use:  "omp <idle|working|blocked> <session-id>",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return nil
			}
			log, err := openHookLog(a.tasks.Dir())
			if err != nil {
				return nil
			}
			defer func() { _ = log.Close() }()
			r := task.StateReport{
				Agent: "omp", State: args[0], SessionID: args[1],
				TaskID: os.Getenv("MULTIROOT_TASK_ID"), PaneID: os.Getenv("HERDR_PANE_ID"),
			}
			reg, err := reportOmp(cmd.Context(), a, r)
			switch {
			case r.State != "idle":
			case err != nil:
				logHookf(log, "omp: state not reported: %v", err)
			default:
				logHookf(log, "omp: registered %s %s seq=%d", r.TaskID, reg.PaneID, reg.Seq)
			}
			return nil
		},
	}
}

func reportOmp(ctx context.Context, a *app, r task.StateReport) (task.ResumeRegistration, error) {
	switch {
	case r.TaskID == "":
		return task.ResumeRegistration{}, errors.New("MULTIROOT_TASK_ID is not set")
	case r.PaneID == "":
		return task.ResumeRegistration{}, errors.New("HERDR_PANE_ID is not set")
	}
	m := a.localManager()
	if m.Herdr == nil {
		return task.ResumeRegistration{}, herdr.ErrNotFound
	}
	var err error
	if m.Self, _, err = selfPath(); err != nil {
		return task.ResumeRegistration{}, err
	}
	return m.ReportState(ctx, r)
}

func newHookWorkerCmd() *cobra.Command {
	var r task.SessionReport
	cmd := &cobra.Command{
		Use:  "worker",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			m := a.localManager()
			if err := m.RecordSession(cmd.Context(), r); err != nil {
				logHookf(out, "%s: %v", r.Agent, err)
				return nil
			}
			logHookf(out, "%s: stored session %s for task %s", r.Agent, r.SessionID, r.TaskID)
			if m.Herdr == nil {
				logHookf(out, "%s: resume not registered: %v", r.Agent, herdr.ErrNotFound)
				return nil
			}
			var warning error
			if m.Self, warning, err = selfPath(); err != nil {
				logHookf(out, "%s: resume not registered: %v", r.Agent, err)
				return nil
			}
			if warning != nil {
				logHookf(out, "%s: %v", r.Agent, warning)
			}
			// herdr's own Claude integration reports on SessionStart too;
			// reporting after it keeps multiroot's resume command.
			time.Sleep(hookReportDelay)
			reg, err := m.RegisterResume(cmd.Context(), r.TaskID)
			if err != nil {
				logHookf(out, "%s: resume not registered: %v", r.Agent, err)
				return nil
			}
			logHookf(out, "%s: registered %s %s seq=%d", r.Agent, r.TaskID, reg.PaneID, reg.Seq)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&r.Agent, "agent", "", "")
	f.StringVar(&r.TaskID, "task", "", "")
	f.StringVar(&r.PaneID, "pane", "", "")
	f.StringVar(&r.SessionID, "session", "", "")
	f.StringVar(&r.Cwd, "cwd", "", "")
	f.StringVar(&r.Transcript, "transcript", "", "")
	return cmd
}

func openHookLog(stateDir string) (*os.File, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(stateDir, "hook.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	// Every session start, /clear and resume appends to the log; old lines
	// are only useful while the problem they show is fresh.
	if fi, err := f.Stat(); err == nil && fi.Size() > maxHookLog {
		_ = f.Truncate(0)
	}
	return f, nil
}

func logHookf(w io.Writer, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	// Values come from the agent's payload and env: a newline in one would
	// start a line of its own, and other bytes would reach a terminal.
	if !utf8.ValidString(msg) || strings.ContainsFunc(msg, func(r rune) bool { return !strconv.IsPrint(r) }) {
		q := strconv.Quote(msg)
		msg = q[1 : len(q)-1]
	}
	_, _ = fmt.Fprintf(w, "%s %s\n", time.Now().UTC().Format(time.RFC3339), msg)
}
