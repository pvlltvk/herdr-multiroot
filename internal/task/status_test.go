package task

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

type statusAgent struct {
	pane   string
	status string
}

func listJSON(t *testing.T, key string, items []map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"id": "cli", "result": map[string]any{key: items}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// workspaceListJSON lists herdr workspaces given as "id=label".
func workspaceListJSON(t *testing.T, workspaces ...string) []byte {
	t.Helper()
	items := make([]map[string]any, 0, len(workspaces))
	for _, w := range workspaces {
		id, label, _ := strings.Cut(w, "=")
		items = append(items, map[string]any{"workspace_id": id, "label": label})
	}
	return listJSON(t, "workspaces", items)
}

func tabListJSON(t *testing.T, workspaceID string, tabIDs ...string) []byte {
	t.Helper()
	items := make([]map[string]any, 0, len(tabIDs))
	for _, id := range tabIDs {
		items = append(items, map[string]any{"tab_id": id, "workspace_id": workspaceID, "label": id})
	}
	return listJSON(t, "tabs", items)
}

func agentListJSON(t *testing.T, agents ...statusAgent) []byte {
	t.Helper()
	items := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		items = append(items, map[string]any{"agent": "claude", "agent_status": a.status, "pane_id": a.pane})
	}
	return listJSON(t, "agents", items)
}

func statusTask(workspace, name, herdrWS, tab, pane string) Task {
	t := sampleTask(name)
	t.Workspace = workspace
	t.Name = name
	t.Herdr = HerdrRef{WorkspaceID: herdrWS, TabID: tab, PaneID: pane}
	return t
}

func newStatusHerdr(workspaces, agents []byte, tabs map[string][]byte) *fakeHerdr {
	f := &fakeHerdr{handlers: map[string]herdrHandler{
		"workspace list": replyWith(workspaces),
		"agent list":     replyWith(agents),
		"tab list": func(args []string) ([]byte, error) {
			if len(args) != 4 || args[2] != "--workspace" {
				return nil, errors.New("tab list: unexpected args")
			}
			out, ok := tabs[args[3]]
			if !ok {
				return nil, errors.New("tab list: unexpected workspace " + args[3])
			}
			return out, nil
		},
	}}
	return f
}

func statusesOf(got []Status) map[string]string {
	m := map[string]string{}
	for _, s := range got {
		m[s.Name] = s.Status
	}
	return m
}

func TestStatus_ReturnsEmptyWithoutHerdrCalls_WhenNoTasks(t *testing.T) {
	f := &fakeHerdr{handlers: map[string]herdrHandler{}}
	m, _ := newOpenManager(t, f, shopWorkspace())

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("statuses = %+v, want none", got)
	}
	f.assertCalls(t)
}

func TestStatus_QueriesHerdrOncePerListedWorkspace(t *testing.T) {
	f := newStatusHerdr(
		workspaceListJSON(t, "w1=shop", "w2=infra"),
		agentListJSON(t),
		map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t1", "w1:t2"), "w2": tabListJSON(t, "w2", "w2:t1")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store,
		statusTask("shop", "a", "w1", "w1:t1", "w1:p1"),
		statusTask("shop", "b", "w1", "w1:t2", "w1:p2"),
		statusTask("infra", "c", "w2", "w2:t1", "w2:p1"),
		statusTask("infra", "gone", "w9", "w9:t1", "w9:p1"),
	)

	if _, err := m.Status(context.Background()); err != nil {
		t.Fatal(err)
	}

	f.assertCalls(t,
		[]string{"workspace", "list"},
		[]string{"tab", "list", "--workspace", "w1"},
		[]string{"tab", "list", "--workspace", "w2"},
		[]string{"agent", "list"},
	)
}

func TestStatus_MapsTasksToStatuses(t *testing.T) {
	f := newStatusHerdr(
		workspaceListJSON(t, "w1=shop"),
		agentListJSON(t,
			statusAgent{"w1:p1", "blocked"},
			statusAgent{"w1:p2", "done"},
			statusAgent{"w1:p3", "working"},
			statusAgent{"w1:p4", "idle"},
			statusAgent{"w1:p5", "unknown"},
			statusAgent{"w1:other", "working"},
		),
		map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t1", "w1:t2", "w1:t3", "w1:t4", "w1:t5", "w1:t6")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store,
		statusTask("shop", "blocked", "w1", "w1:t1", "w1:p1"),
		statusTask("shop", "done", "w1", "w1:t2", "w1:p2"),
		statusTask("shop", "working", "w1", "w1:t3", "w1:p3"),
		statusTask("shop", "idle", "w1", "w1:t4", "w1:p4"),
		statusTask("shop", "unknown", "w1", "w1:t5", "w1:p5"),
		statusTask("shop", "nopane", "w1", "w1:t6", "w1:p6"),
		statusTask("shop", "notab", "w1", "w1:t7", "w1:p7"),
		statusTask("shop", "nows", "w9", "w9:t1", "w9:p1"),
		statusTask("shop", "noids", "", "", ""),
	)

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"blocked": "blocked",
		"done":    "done",
		"working": "working",
		"idle":    "idle",
		"unknown": "unknown",
		"nopane":  StatusStopped,
		"notab":   StatusClosed,
		"nows":    StatusClosed,
		"noids":   StatusClosed,
	}
	if !reflect.DeepEqual(statusesOf(got), want) {
		t.Fatalf("statuses = %v, want %v", statusesOf(got), want)
	}
}

func TestStatus_DoesNotQueryTabs_WhenWorkspaceIsNotListed(t *testing.T) {
	f := newStatusHerdr(workspaceListJSON(t, "w1=shop"), agentListJSON(t), map[string][]byte{})
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store, statusTask("shop", "a", "w9", "w9:t1", "w9:p1"))

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != StatusClosed {
		t.Fatalf("statuses = %+v, want one closed", got)
	}
	f.assertCalls(t, []string{"workspace", "list"}, []string{"agent", "list"})
}

func TestStatus_ShowsClosed_WhenWorkspaceIDIsReusedByAnotherWorkspace(t *testing.T) {
	f := newStatusHerdr(
		workspaceListJSON(t, "w1=blog"),
		agentListJSON(t, statusAgent{"w1:p1", "working"}),
		map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t1")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t1", "w1:p1"))

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != StatusClosed {
		t.Fatalf("statuses = %+v, want one closed", got)
	}
	f.assertCalls(t, []string{"workspace", "list"}, []string{"agent", "list"})
}

func TestStatus_TakesMoreUrgentOfPaneAndTabStatus(t *testing.T) {
	tests := []struct {
		pane, tab, want string
	}{
		{"idle", "blocked", "blocked"},
		{"idle", "working", "working"},
		{"working", "idle", "working"},
		{"idle", "unknown", "idle"},
		{"blocked", "", "blocked"},
	}
	for _, tc := range tests {
		t.Run(tc.pane+"/"+tc.tab, func(t *testing.T) {
			tabs := listJSON(t, "tabs", []map[string]any{{"tab_id": "w1:t2", "workspace_id": "w1", "agent_status": tc.tab}})
			f := newStatusHerdr(
				workspaceListJSON(t, "w1=shop"),
				agentListJSON(t, statusAgent{"w1:p2", tc.pane}),
				map[string][]byte{"w1": tabs},
			)
			m, store := newOpenManager(t, f, shopWorkspace())
			seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t2", "w1:p2"))

			got, err := m.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Status != tc.want {
				t.Fatalf("statuses = %v, want %s", statusesOf(got), tc.want)
			}
		})
	}
}

func TestStatus_ShowsSplitPaneAttention_WhenRootAgentIsGone(t *testing.T) {
	for tab, want := range map[string]string{
		"working": "working",
		"blocked": "blocked",
		"done":    "done",
		"idle":    StatusStopped,
		"unknown": StatusStopped,
		"":        StatusStopped,
	} {
		t.Run(tab, func(t *testing.T) {
			tabs := listJSON(t, "tabs", []map[string]any{{"tab_id": "w1:t2", "workspace_id": "w1", "agent_status": tab}})
			f := newStatusHerdr(workspaceListJSON(t, "w1=shop"), agentListJSON(t), map[string][]byte{"w1": tabs})
			m, store := newOpenManager(t, f, shopWorkspace())
			seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t2", "w1:p2"))

			got, err := m.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Status != want {
				t.Fatalf("statuses = %v, want %s", statusesOf(got), want)
			}
		})
	}
}

func TestStatus_KeepsTaskFields(t *testing.T) {
	f := newStatusHerdr(
		workspaceListJSON(t, "w1=shop"),
		agentListJSON(t, statusAgent{"w1:p1", "working"}),
		map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t1")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	want := statusTask("shop", "a", "w1", "w1:t1", "w1:p1")
	seedTasks(t, store, want)

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != want.ID || got[0].Workspace != "shop" || got[0].Agent != "claude" || got[0].Herdr != want.Herdr {
		t.Fatalf("statuses = %+v, want task %+v", got, want)
	}
}

func TestStatus_UsesFixtures(t *testing.T) {
	f := newStatusHerdr(
		herdrFixture(t, "workspace-list.json"),
		herdrFixture(t, "agent-list.json"),
		map[string][]byte{"w1": herdrFixture(t, "tab-list.json")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store,
		statusTask("shop", "live", "w1", "w1:t2", "w1:p2"),
		statusTask("shop", "home", "w1", "w1:t1", "w1:p1"),
	)

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"live": "unknown", "home": StatusStopped}
	if !reflect.DeepEqual(statusesOf(got), want) {
		t.Fatalf("statuses = %v, want %v", statusesOf(got), want)
	}
}

func TestStatus_ShowsStopped_WhenAgentListIsEmpty(t *testing.T) {
	f := newStatusHerdr(
		herdrFixture(t, "workspace-list.json"),
		herdrFixture(t, "agent-list-empty.json"),
		map[string][]byte{"w1": herdrFixture(t, "tab-list.json")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t2", "w1:p2"))

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != StatusStopped {
		t.Fatalf("statuses = %+v, want one stopped", got)
	}
}

func TestStatus_SortsByStatusRankThenWorkspaceThenName(t *testing.T) {
	tabs := []string{"w1:t1", "w1:t2", "w1:t3", "w1:t4", "w1:t5", "w1:t6", "w1:t7", "w1:t8", "w1:t9", "w1:t10"}
	f := newStatusHerdr(
		workspaceListJSON(t, "w1=shop", "w2=api"),
		agentListJSON(t,
			statusAgent{"w1:p1", "idle"},
			statusAgent{"w1:p2", "blocked"},
			statusAgent{"w1:p3", "working"},
			statusAgent{"w1:p4", "done"},
			statusAgent{"w1:p5", "unknown"},
			statusAgent{"w1:p6", "futurestatus"},
			statusAgent{"w1:p7", "blocked"},
			statusAgent{"w2:p8", "blocked"},
		),
		map[string][]byte{"w1": tabListJSON(t, "w1", tabs...), "w2": tabListJSON(t, "w2", "w2:t8")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store,
		statusTask("shop", "closed", "w9", "w9:t1", "w9:p1"),
		statusTask("shop", "stopped", "w1", "w1:t9", "w1:p9"),
		statusTask("shop", "idle", "w1", "w1:t1", "w1:p1"),
		statusTask("shop", "blocked-b", "w1", "w1:t2", "w1:p2"),
		statusTask("shop", "working", "w1", "w1:t3", "w1:p3"),
		statusTask("shop", "done", "w1", "w1:t4", "w1:p4"),
		statusTask("shop", "unknown", "w1", "w1:t5", "w1:p5"),
		statusTask("shop", "future", "w1", "w1:t6", "w1:p6"),
		statusTask("shop", "blocked-a", "w1", "w1:t7", "w1:p7"),
		statusTask("api", "blocked-z", "w2", "w2:t8", "w2:p8"),
	)

	got, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var order []string
	for _, s := range got {
		order = append(order, s.Workspace+"/"+s.Name)
	}
	want := []string{
		"api/blocked-z", "shop/blocked-a", "shop/blocked-b",
		"shop/done", "shop/working", "shop/idle",
		"shop/future", "shop/unknown",
		"shop/stopped", "shop/closed",
	}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %q, want %q", order, want)
	}
}

func TestStatus_ReturnsErrServerUnreachable_WhenHerdrIsDown(t *testing.T) {
	f := &fakeHerdr{handlers: map[string]herdrHandler{
		"workspace list": failWith(herdrFixture(t, "server-down.stderr")),
	}}
	m, store := newOpenManager(t, f, shopWorkspace())
	seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t1", "w1:p1"))

	got, err := m.Status(context.Background())
	if !errors.Is(err, herdr.ErrServerUnreachable) {
		t.Fatalf("err = %v, want herdr.ErrServerUnreachable", err)
	}
	if got != nil {
		t.Fatalf("statuses = %+v, want nil", got)
	}
}
