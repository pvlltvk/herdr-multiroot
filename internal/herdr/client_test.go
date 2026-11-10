package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	calls   [][]string
	respond func(ctx context.Context, args []string) ([]byte, error)
}

func (f *fakeRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	return f.respond(ctx, args)
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func replying(t *testing.T, name string) *fakeRunner {
	t.Helper()
	out := fixture(t, name)
	return &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return out, nil }}
}

func failing(t *testing.T, name string) *fakeRunner {
	t.Helper()
	stderr := fixture(t, name)
	return &fakeRunner{respond: func(context.Context, []string) ([]byte, error) {
		return nil, &ExitError{Stderr: stderr, Err: errors.New("exit status 1")}
	}}
}

func assertArgs(t *testing.T, r *fakeRunner, want ...string) {
	t.Helper()
	if len(r.calls) != 1 {
		t.Fatalf("got %d calls, want 1: %q", len(r.calls), r.calls)
	}
	if !reflect.DeepEqual(r.calls[0], want) {
		t.Fatalf("args = %q, want %q", r.calls[0], want)
	}
}

func TestCreateWorkspace(t *testing.T) {
	r := replying(t, "workspace-create.json")
	c := NewWithRunner(r)
	got, err := c.CreateWorkspace(context.Background(), CreateOpts{Cwd: "/tmp/wsx/repo", Label: "shop", Env: []string{"A=1", "B=2"}})
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "workspace", "create", "--cwd", "/tmp/wsx/repo", "--label", "shop", "--no-focus", "--env", "A=1", "--env", "B=2")
	if got.Workspace.ID != "w1" || got.Workspace.Label != "shop" {
		t.Errorf("workspace = %+v", got.Workspace)
	}
	if got.Tab.ID != "w1:t1" || got.RootPane.ID != "w1:p1" || got.RootPane.Cwd != "/tmp/wsx/repo" {
		t.Errorf("tab = %+v, root pane = %+v", got.Tab, got.RootPane)
	}
}

func TestCreateTab(t *testing.T) {
	r := replying(t, "tab-create.json")
	c := NewWithRunner(r)
	got, err := c.CreateTab(context.Background(), "w1", CreateOpts{Cwd: "/tmp/wsx/repo", Label: "t1", Env: []string{"MULTIROOT_TASK_ID=x"}})
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "tab", "create", "--workspace", "w1", "--cwd", "/tmp/wsx/repo", "--label", "t1", "--no-focus", "--env", "MULTIROOT_TASK_ID=x")
	if got.Tab.ID != "w1:t2" || got.Tab.Label != "t1" || got.RootPane.ID != "w1:p2" {
		t.Errorf("got %+v", got)
	}
}

func TestCreateFocused(t *testing.T) {
	r := replying(t, "tab-create.json")
	c := NewWithRunner(r)
	if _, err := c.CreateTab(context.Background(), "w1", CreateOpts{Cwd: "/r", Label: "t1", Focus: true}); err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "tab", "create", "--workspace", "w1", "--cwd", "/r", "--label", "t1")
}

func TestListWorkspaces(t *testing.T) {
	r := replying(t, "workspace-list.json")
	got, err := NewWithRunner(r).ListWorkspaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "workspace", "list")
	if len(got) != 1 || got[0].ID != "w1" || got[0].Label != "shop" || got[0].ActiveTabID != "w1:t2" {
		t.Errorf("got %+v", got)
	}
}

func TestListTabs(t *testing.T) {
	r := replying(t, "tab-list.json")
	got, err := NewWithRunner(r).ListTabs(context.Background(), "w1")
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "tab", "list", "--workspace", "w1")
	want := []Tab{
		{ID: "w1:t1", WorkspaceID: "w1", Label: "home", Number: 1, AgentStatus: "unknown", PaneCount: 1},
		{ID: "w1:t2", WorkspaceID: "w1", Label: "t1", Number: 2, AgentStatus: "unknown", PaneCount: 1, Focused: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestListPanes(t *testing.T) {
	r := replying(t, "pane-list.json")
	got, err := NewWithRunner(r).ListPanes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "pane", "list")
	var found bool
	for _, p := range got {
		if p.ID == "w1:p2" {
			found = true
			if p.Agent != "claude" || p.TabID != "w1:t2" || p.WorkspaceID != "w1" {
				t.Errorf("pane = %+v", p)
			}
		}
	}
	if !found {
		t.Errorf("pane w1:p2 missing in %+v", got)
	}
}

func TestListAgents(t *testing.T) {
	r := replying(t, "agent-list.json")
	got, err := NewWithRunner(r).ListAgents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "agent", "list")
	want := []Agent{{Agent: "claude", AgentStatus: "unknown", PaneID: "w1:p2", TabID: "w1:t2", WorkspaceID: "w1", Cwd: "/tmp/wsx/repo"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}

	got, err = NewWithRunner(replying(t, "agent-list-empty.json")).ListAgents(context.Background())
	if err != nil || len(got) != 0 {
		t.Errorf("empty list: got %+v, %v", got, err)
	}
}

func TestSimpleCommands(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		call    func(*Client) error
		args    []string
	}{
		{"rename tab", "tab-rename.json", func(c *Client) error { return c.RenameTab(context.Background(), "w1:t1", "home") }, []string{"tab", "rename", "w1:t1", "home"}},
		{"focus tab", "tab-focus.json", func(c *Client) error { return c.FocusTab(context.Background(), "w1:t2") }, []string{"tab", "focus", "w1:t2"}},
		{"close tab", "tab-close.json", func(c *Client) error { return c.CloseTab(context.Background(), "w1:t2") }, []string{"tab", "close", "w1:t2"}},
		{"focus workspace", "workspace-close.json", func(c *Client) error { return c.FocusWorkspace(context.Background(), "w1") }, []string{"workspace", "focus", "w1"}},
		{"close workspace", "workspace-close.json", func(c *Client) error { return c.CloseWorkspace(context.Background(), "w1") }, []string{"workspace", "close", "w1"}},
		{"open plugin pane", "tab-close.json", func(c *Client) error { return c.OpenPluginPane(context.Background(), "multiroot", "ui") }, []string{"plugin", "pane", "open", "--plugin", "multiroot", "--entrypoint", "ui"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := replying(t, tc.fixture)
			if err := tc.call(NewWithRunner(r)); err != nil {
				t.Fatal(err)
			}
			assertArgs(t, r, tc.args...)
		})
	}
}

func TestRunInPane(t *testing.T) {
	r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return nil, nil }}
	if err := NewWithRunner(r).RunInPane(context.Background(), "w1:p2", "claude --add-dir '/a b'"); err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "pane", "run", "w1:p2", "claude --add-dir '/a b'")
}

func TestReadPane(t *testing.T) {
	r := replying(t, "pane-read.txt")
	got, err := NewWithRunner(r).ReadPane(context.Background(), "w1:p2", 5)
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "pane", "read", "w1:p2", "--lines", "5")
	if !strings.Contains(got, "fake claude") {
		t.Errorf("got %q", got)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		fixture string
		target  error
		message string
	}{
		{"server-down.stderr", ErrServerUnreachable, "no herdr server is running"},
		{"tab-list-missing.stderr", ErrWorkspaceNotFound, "workspace w99 not found"},
		{"tab-close-missing.stderr", ErrTabNotFound, "tab w99:t9 not found"},
		{"ui-busy.stderr", ErrUIBusy, "a popup pane is already open"},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			_, err := NewWithRunner(failing(t, tc.fixture)).ListTabs(context.Background(), "w99")
			if !errors.Is(err, tc.target) {
				t.Fatalf("err = %v, want %v", err, tc.target)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("err = %q, want it to contain %q", err, tc.message)
			}
		})
	}
}

func TestErrorWithoutJSON(t *testing.T) {
	r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) {
		return nil, &ExitError{Stderr: []byte("boom\n"), Err: errors.New("exit status 2")}
	}}
	_, err := NewWithRunner(r).ListWorkspaces(context.Background())
	if err == nil || !strings.Contains(err.Error(), "herdr workspace list") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestTimeout(t *testing.T) {
	r := &fakeRunner{respond: func(ctx context.Context, _ []string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	c := NewWithRunner(r)
	c.Timeout = 50 * time.Millisecond
	start := time.Now()
	_, err := c.ListTabs(context.Background(), "w1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if !strings.Contains(err.Error(), "herdr tab list") {
		t.Errorf("err = %q, want the command name", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("timeout took %v", time.Since(start))
	}
}

func TestNewMissingBinary(t *testing.T) {
	t.Setenv("HERDR_BIN_PATH", filepath.Join(t.TempDir(), "nonexistent"))
	if _, err := New(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("HERDR_BIN_PATH missing: err = %v, want ErrNotFound", err)
	}

	t.Setenv("HERDR_BIN_PATH", "")
	t.Setenv("PATH", t.TempDir())
	if _, err := New(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not on PATH: err = %v, want ErrNotFound", err)
	}
}

func TestExecRunner(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "herdr")
	script := `#!/bin/sh
if [ "$1" = fail ]; then
  echo '{"error":{"code":"tab_not_found","message":"tab x not found"}}' >&2
  exit 1
fi
printf '{"result":{"type":"ok","args":"%s"}}' "$*"
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", bin)
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CloseTab(context.Background(), "w1:t2"); err != nil {
		t.Fatalf("CloseTab: %v", err)
	}

	out, err := c.runner.Run(context.Background(), "fail")
	if out != nil {
		t.Errorf("stdout on failure = %q", out)
	}
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || !strings.Contains(string(exitErr.Stderr), "tab_not_found") {
		t.Fatalf("err = %v, want *ExitError with stderr", err)
	}
}

func TestReportTokens(t *testing.T) {
	tests := []struct {
		name   string
		report func(c *Client) error
		want   []string
	}{
		{
			"workspace token",
			func(c *Client) error {
				return c.ReportWorkspaceToken(context.Background(), "w1", "multiroot", 42, "repos", "api main*")
			},
			[]string{"workspace", "report-metadata", "w1", "--source", "multiroot", "--seq", "42", "--token", "repos=api main*"},
		},
		{
			"empty workspace token is cleared",
			func(c *Client) error {
				return c.ReportWorkspaceToken(context.Background(), "w1", "multiroot", 43, "repos", "")
			},
			[]string{"workspace", "report-metadata", "w1", "--source", "multiroot", "--seq", "43", "--clear-token", "repos"},
		},
		{
			"pane token",
			func(c *Client) error {
				return c.ReportPaneToken(context.Background(), "w1:p2", "multiroot", 44, "task", "api +2*")
			},
			[]string{"pane", "report-metadata", "w1:p2", "--source", "multiroot", "--seq", "44", "--token", "task=api +2*"},
		},
		{
			"empty pane token is cleared",
			func(c *Client) error {
				return c.ReportPaneToken(context.Background(), "w1:p2", "multiroot", 45, "task", "")
			},
			[]string{"pane", "report-metadata", "w1:p2", "--source", "multiroot", "--seq", "45", "--clear-token", "task"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return nil, nil }}
			if err := tt.report(NewWithRunner(r)); err != nil {
				t.Fatal(err)
			}
			assertArgs(t, r, tt.want...)
		})
	}
}

func TestRenameWorkspace(t *testing.T) {
	r := replying(t, "tab-rename.json")
	if err := NewWithRunner(r).RenameWorkspace(context.Background(), "w1", "my shop"); err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "workspace", "rename", "w1", "my shop")
}

func TestRenameWorkspace_ReturnsRunnerError(t *testing.T) {
	r := failing(t, "server-down.stderr")
	err := NewWithRunner(r).RenameWorkspace(context.Background(), "w1", "shop")
	if !errors.Is(err, ErrServerUnreachable) {
		t.Fatalf("err = %v, want ErrServerUnreachable", err)
	}
}
