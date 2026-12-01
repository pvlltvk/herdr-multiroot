package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

// execAgent replaces this process with the agent. Tests swap it out.
var execAgent = func(dir string, argv, env []string) error {
	if err := os.Chdir(dir); err != nil {
		return err
	}
	// LookPath reads this process's PATH, which the task env may change.
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			if err := os.Setenv("PATH", v); err != nil {
				return err
			}
		}
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, argv, env)
}

// newRelaunchCmd runs a task's agent in the current pane, resumed when its
// session is known. Reopen types it and herdr runs it after a restart, so
// neither keeps the agent's command line or the workspace env.
func newRelaunchCmd() *cobra.Command {
	var fresh bool
	cmd := &cobra.Command{
		Use:   "relaunch [--fresh] <task-id>",
		Short: "Run a task's agent here, resumed when its session is known",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			m := a.localManager()
			var warning error
			if m.Self, warning, err = selfPath(); err != nil {
				return err
			}
			if warning != nil {
				logRelaunchWarnings(m.Store.Dir(), args[0], []string{warning.Error()})
			}
			r, err := m.Relaunch(cmd.Context(), args[0], fresh)
			if err != nil {
				return fmt.Errorf("relaunch task %s: %w", args[0], err)
			}
			logRelaunchWarnings(m.Store.Dir(), args[0], r.Warnings)
			if err := execAgent(r.Dir, r.Argv, mergeEnv(os.Environ(), r.Env)); err != nil {
				return fmt.Errorf("relaunch task %s: run %s: %w", args[0], r.Argv[0], err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fresh, "fresh", false, "start a new conversation even when a session is stored")
	return cmd
}

// logRelaunchWarnings keeps the warnings in hook.log: after a herdr restart
// no one sees this pane before the agent takes it over.
func logRelaunchWarnings(stateDir, taskID string, warnings []string) {
	if len(warnings) == 0 {
		return
	}
	log, err := openHookLog(stateDir)
	if err != nil {
		return
	}
	defer func() { _ = log.Close() }()
	for _, w := range warnings {
		logHookf(log, "relaunch %s: %s", taskID, w)
	}
}

// mergeEnv is base with the variables in add set, each key once, the last
// value winning.
func mergeEnv(base, add []string) []string {
	all := append(append([]string{}, base...), add...)
	last := map[string]int{}
	for i, kv := range all {
		k, _, _ := strings.Cut(kv, "=")
		last[k] = i
	}
	out := make([]string, 0, len(last))
	for i, kv := range all {
		k, _, _ := strings.Cut(kv, "=")
		if last[k] == i {
			out = append(out, kv)
		}
	}
	return out
}
