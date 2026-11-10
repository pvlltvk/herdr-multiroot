// Package herdr drives the herdr terminal multiplexer through its CLI.
package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout bounds every herdr call unless Client.Timeout overrides it.
const DefaultTimeout = 10 * time.Second

var (
	ErrNotFound          = errors.New("herdr binary not found (set HERDR_BIN_PATH or add herdr to PATH)")
	ErrServerUnreachable = errors.New("herdr server is not reachable")
	ErrWorkspaceNotFound = errors.New("herdr workspace not found")
	ErrTabNotFound       = errors.New("herdr tab not found")
	ErrUIBusy            = errors.New("a herdr popup is already open")
)

var errorCodes = map[string]error{
	"server_not_running":  ErrServerUnreachable,
	"workspace_not_found": ErrWorkspaceNotFound,
	"tab_not_found":       ErrTabNotFound,
	"ui_busy":             ErrUIBusy,
}

// Runner runs the herdr binary and returns its stdout. A non-zero exit is
// reported as *ExitError.
type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// ExitError is a failed herdr invocation with its stderr.
type ExitError struct {
	Stderr []byte
	Err    error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// APIError is an error reported by herdr as JSON on stderr.
type APIError struct {
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Message }

func (e *APIError) Is(target error) bool { return errorCodes[e.Code] == target }

type execRunner struct{ bin string }

func (r execRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &ExitError{Stderr: stderr.Bytes(), Err: err}
	}
	return stdout.Bytes(), nil
}

// Client is a typed wrapper over the herdr CLI.
type Client struct {
	runner  Runner
	Timeout time.Duration
}

// New returns a client for $HERDR_BIN_PATH, or for herdr on PATH when unset.
func New() (*Client, error) {
	bin := os.Getenv("HERDR_BIN_PATH")
	if bin == "" {
		path, err := exec.LookPath("herdr")
		if err != nil {
			return nil, ErrNotFound
		}
		bin = path
	} else if _, err := os.Stat(bin); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, bin)
	}
	return NewWithRunner(execRunner{bin: bin}), nil
}

// NewWithRunner returns a client that runs herdr through r.
func NewWithRunner(r Runner) *Client {
	return &Client{runner: r, Timeout: DefaultTimeout}
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	name := commandName(args)
	out, err := c.runner.Run(ctx, args...)
	if err == nil {
		return out, nil
	}
	if exitErr, ok := errors.AsType[*ExitError](err); ok {
		var body struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(exitErr.Stderr, &body) == nil && body.Error != nil {
			return nil, fmt.Errorf("%s: %w", name, &APIError{Code: body.Error.Code, Message: body.Error.Message})
		}
		if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
			return nil, fmt.Errorf("%s: %s: %w", name, msg, err)
		}
	}
	return nil, fmt.Errorf("%s: %w", name, err)
}

func commandName(args []string) string {
	return "herdr " + strings.Join(args[:min(2, len(args))], " ")
}

func (c *Client) call(ctx context.Context, result any, args ...string) error {
	out, err := c.run(ctx, args...)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	var body struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		return fmt.Errorf("%s: decode output: %w", commandName(args), err)
	}
	if err := json.Unmarshal(body.Result, result); err != nil {
		return fmt.Errorf("%s: decode result: %w", commandName(args), err)
	}
	return nil
}

func createArgs(o CreateOpts) []string {
	args := []string{"--cwd", o.Cwd, "--label", o.Label}
	if !o.Focus {
		args = append(args, "--no-focus")
	}
	for _, kv := range o.Env {
		args = append(args, "--env", kv)
	}
	return args
}

// CreateWorkspace runs `herdr workspace create`.
func (c *Client) CreateWorkspace(ctx context.Context, o CreateOpts) (CreatedWorkspace, error) {
	var res CreatedWorkspace
	err := c.call(ctx, &res, append([]string{"workspace", "create"}, createArgs(o)...)...)
	return res, err
}

// ListWorkspaces runs `herdr workspace list`.
func (c *Client) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	var res struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	err := c.call(ctx, &res, "workspace", "list")
	return res.Workspaces, err
}

// FocusWorkspace runs `herdr workspace focus`.
func (c *Client) FocusWorkspace(ctx context.Context, id string) error {
	return c.call(ctx, nil, "workspace", "focus", id)
}

// CloseWorkspace runs `herdr workspace close`.
func (c *Client) CloseWorkspace(ctx context.Context, id string) error {
	return c.call(ctx, nil, "workspace", "close", id)
}

// CreateTab runs `herdr tab create` in the given workspace.
func (c *Client) CreateTab(ctx context.Context, workspaceID string, o CreateOpts) (CreatedTab, error) {
	var res CreatedTab
	args := append([]string{"tab", "create", "--workspace", workspaceID}, createArgs(o)...)
	err := c.call(ctx, &res, args...)
	return res, err
}

// ListTabs runs `herdr tab list` for one workspace.
func (c *Client) ListTabs(ctx context.Context, workspaceID string) ([]Tab, error) {
	var res struct {
		Tabs []Tab `json:"tabs"`
	}
	err := c.call(ctx, &res, "tab", "list", "--workspace", workspaceID)
	return res.Tabs, err
}

// RenameWorkspace runs `herdr workspace rename`.
func (c *Client) RenameWorkspace(ctx context.Context, id, label string) error {
	return c.call(ctx, nil, "workspace", "rename", id, label)
}

// RenameTab runs `herdr tab rename`.
func (c *Client) RenameTab(ctx context.Context, id, label string) error {
	return c.call(ctx, nil, "tab", "rename", id, label)
}

// FocusTab runs `herdr tab focus`.
func (c *Client) FocusTab(ctx context.Context, id string) error {
	return c.call(ctx, nil, "tab", "focus", id)
}

// CloseTab runs `herdr tab close`.
func (c *Client) CloseTab(ctx context.Context, id string) error {
	return c.call(ctx, nil, "tab", "close", id)
}

// ListPanes runs `herdr pane list`.
func (c *Client) ListPanes(ctx context.Context) ([]Pane, error) {
	var res struct {
		Panes []Pane `json:"panes"`
	}
	err := c.call(ctx, &res, "pane", "list")
	return res.Panes, err
}

// RunInPane types command into the pane's shell and presses Enter.
func (c *Client) RunInPane(ctx context.Context, paneID, command string) error {
	return c.call(ctx, nil, "pane", "run", paneID, command)
}

// ReadPane returns the last lines of the pane's screen as plain text.
func (c *Client) ReadPane(ctx context.Context, paneID string, lines int) (string, error) {
	out, err := c.run(ctx, "pane", "read", paneID, "--lines", strconv.Itoa(lines))
	return string(out), err
}

// ListAgents runs `herdr agent list`.
func (c *Client) ListAgents(ctx context.Context) ([]Agent, error) {
	var res struct {
		Agents []Agent `json:"agents"`
	}
	err := c.call(ctx, &res, "agent", "list")
	return res.Agents, err
}

// OpenPluginPane opens a plugin's pane entrypoint (a popup for multiroot).
func (c *Client) OpenPluginPane(ctx context.Context, pluginID, entrypoint string) error {
	return c.call(ctx, nil, "plugin", "pane", "open", "--plugin", pluginID, "--entrypoint", entrypoint)
}

// ReportWorkspaceToken sets a display token shown as $name in herdr's
// sidebar space rows, or clears it when value is empty. herdr ignores a
// report whose seq is not above the last one it accepted from source.
func (c *Client) ReportWorkspaceToken(ctx context.Context, workspaceID, source string, seq int64, name, value string) error {
	return c.call(ctx, nil, reportArgs("workspace", workspaceID, source, seq, name, value)...)
}

// ReportPaneToken is ReportWorkspaceToken for a pane, shown in the sidebar's
// agent rows.
func (c *Client) ReportPaneToken(ctx context.Context, paneID, source string, seq int64, name, value string) error {
	return c.call(ctx, nil, reportArgs("pane", paneID, source, seq, name, value)...)
}

// reportArgs puts the id before the flags: herdr 0.9 rejects it after them.
func reportArgs(kind, id, source string, seq int64, name, value string) []string {
	args := []string{kind, "report-metadata", id, "--source", source, "--seq", strconv.FormatInt(seq, 10)}
	if value == "" {
		return append(args, "--clear-token", name)
	}
	return append(args, "--token", name+"="+value)
}
