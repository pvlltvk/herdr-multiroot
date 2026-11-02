package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

const (
	lsWorkspaceList = `{"id":"cli:workspace:list","result":{"type":"workspace_list","workspaces":[{"workspace_id":"w1","label":"shop","number":1,"focused":true,"agent_status":"working","active_tab_id":"w1:t2","tab_count":2,"pane_count":2}]}}`
	lsTabList       = `{"id":"cli:tab:list","result":{"type":"tab_list","tabs":[{"tab_id":"w1:t1","workspace_id":"w1","label":"home","number":1},{"tab_id":"w1:t2","workspace_id":"w1","label":"fix-auth","number":2}]}}`
	lsAgentList     = `{"id":"cli:agent:list","result":{"type":"agent_list","agents":[{"agent":"claude","agent_status":"working","pane_id":"w1:p2","tab_id":"w1:t2","workspace_id":"w1"}]}}`
	lsServerDown    = `{"id":"cli:workspace:list","error":{"code":"server_not_running","message":"no herdr server is running; run herdr to start or attach it"}}`
)

func fakeHerdrBin(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "herdr")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", path)
	return path
}

func liveHerdr(t *testing.T) {
	t.Helper()
	fakeHerdrBin(t, `case "$1 $2" in
"workspace list") cat <<'EOF_JSON'
`+lsWorkspaceList+`
EOF_JSON
;;
"tab list") cat <<'EOF_JSON'
`+lsTabList+`
EOF_JSON
;;
"agent list") cat <<'EOF_JSON'
`+lsAgentList+`
EOF_JSON
;;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`)
}

func seedLsTasks(t *testing.T, e testEnv, tasks ...task.Task) {
	t.Helper()
	err := task.NewStore(e.stateDir()).Update(func(st *task.State) error {
		st.Tasks = append(st.Tasks, tasks...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func lsTask(id, ws, name, tab, pane string) task.Task {
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	return task.Task{
		ID: id, Workspace: ws, Name: name, Agent: "claude",
		Dirs:      []string{"/src/" + ws},
		Herdr:     task.HerdrRef{WorkspaceID: "w1", TabID: tab, PaneID: pane},
		CreatedAt: at, UpdatedAt: at,
	}
}

func TestLsJSON(t *testing.T) {
	e := newTestEnv(t)
	liveHerdr(t)
	isolated := lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2")
	isolated.Isolated, isolated.Branch = true, "multiroot/shop/fix-auth"
	seedLsTasks(t, e, isolated, lsTask("bbbb2222", "shop", "add-cache", "w1:t1", "w1:p1"))

	out, _, err := runMultiroot(t, "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}

	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output %q is not a JSON array: %v", out, err)
	}
	want := []map[string]any{
		{
			"id": "aaaa1111", "workspace": "shop", "task": "fix-auth", "agent": "claude", "status": "working",
			"isolated": true, "branch": "multiroot/shop/fix-auth",
			"herdr": map[string]any{"workspace_id": "w1", "tab_id": "w1:t2", "pane_id": "w1:p2"},
		},
		{
			"id": "bbbb2222", "workspace": "shop", "task": "add-cache", "agent": "claude", "status": "stopped",
			"isolated": false, "branch": "",
			"herdr": map[string]any{"workspace_id": "w1", "tab_id": "w1:t1", "pane_id": "w1:p1"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("json = %v, want %v", got, want)
	}
}

func TestLsJSONHasExactlyTheDocumentedKeys(t *testing.T) {
	e := newTestEnv(t)
	liveHerdr(t)
	seedLsTasks(t, e, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))

	out, _, err := runMultiroot(t, "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}

	var got []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 {
		t.Fatalf("output %q: %v", out, err)
	}
	var keys []string
	for k := range got[0] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"agent", "branch", "herdr", "id", "isolated", "status", "task", "workspace"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
	var ref map[string]string
	if err := json.Unmarshal(got[0]["herdr"], &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref) != 3 || ref["workspace_id"] != "w1" || ref["tab_id"] != "w1:t2" || ref["pane_id"] != "w1:p2" {
		t.Fatalf("herdr = %v, want workspace_id, tab_id, pane_id", ref)
	}
}

func TestLsJSONPrintsEmptyArray_WhenNoTasks(t *testing.T) {
	newTestEnv(t)
	liveHerdr(t)

	out, _, err := runMultiroot(t, "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got []any
	if err := json.Unmarshal([]byte(out), &got); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("output %q, want an empty JSON array (err %v)", out, err)
	}
}

func TestLsTable(t *testing.T) {
	e := newTestEnv(t)
	liveHerdr(t)
	isolated := lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2")
	isolated.Isolated = true
	seedLsTasks(t, e, lsTask("bbbb2222", "shop", "add-cache", "w1:t1", "w1:p1"), isolated)

	out, _, err := runMultiroot(t, "ls")
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("output %q, want a header and 2 rows", out)
	}
	if got, want := strings.Fields(lines[0]), []string{"WORKSPACE", "TASK", "AGENT", "ISOLATED", "STATUS"}; !slices.Equal(got, want) {
		t.Errorf("header %q, want columns %q", lines[0], want)
	}
	if strings.Contains(lines[2], "yes") {
		t.Errorf("shared task row %q says yes", lines[2])
	}
	for i, row := range [][]string{
		{"shop", "fix-auth", "claude", "yes", "working"},
		{"shop", "add-cache", "claude", "stopped"},
	} {
		fields := strings.Fields(lines[i+1])
		for _, want := range row {
			if !slices.Contains(fields, want) {
				t.Errorf("row %q lacks %q", lines[i+1], want)
			}
		}
	}
}

func TestLsHintsAtStart_WhenNoTasks(t *testing.T) {
	newTestEnv(t)
	liveHerdr(t)

	out, _, err := runMultiroot(t, "ls")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "multiroot start") {
		t.Errorf("output %q does not mention multiroot start", out)
	}
}

func TestLsFailsNamingHerdr_WhenBinaryIsMissing(t *testing.T) {
	e := newTestEnv(t)
	seedLsTasks(t, e, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))
	t.Setenv("HERDR_BIN_PATH", filepath.Join(t.TempDir(), "nonexistent"))

	for _, args := range [][]string{{"ls"}, {"ls", "--json"}} {
		_, _, err := runMultiroot(t, args...)
		if err == nil || !strings.Contains(err.Error(), "herdr") {
			t.Errorf("multiroot %v: err = %v, want error mentioning herdr", args, err)
		}
	}
}

func TestLsFailsNamingServer_WhenServerIsDown(t *testing.T) {
	e := newTestEnv(t)
	seedLsTasks(t, e, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))
	fakeHerdrBin(t, "cat >&2 <<'EOF_JSON'\n"+lsServerDown+"\nEOF_JSON\nexit 1\n")

	out, _, err := runMultiroot(t, "ls")
	if err == nil || !strings.Contains(err.Error(), "server") {
		t.Fatalf("err = %v, want error mentioning the server", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("stdout = %q, want nothing", out)
	}
}
