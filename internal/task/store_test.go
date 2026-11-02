package task

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

const childDirEnv = "MULTIROOT_TASK_STORE_CHILD_DIR"

func sampleTask(id string) Task {
	at := time.Date(2026, 11, 1, 12, 30, 0, 0, time.UTC)
	return Task{
		ID:             id,
		Workspace:      "shop",
		Name:           "t-" + id,
		Agent:          "claude",
		Isolated:       true,
		Branch:         "multiroot/t-" + id,
		Base:           map[string]string{"/repo/api": "main", "/repo/web": "develop"},
		Dirs:           []string{"/wt/api", "/wt/web"},
		AgentSessionID: "sess-" + id,
		Herdr:          HerdrRef{WorkspaceID: "w1", TabID: "w1:t2", PaneID: "w1:p2"},
		CreatedAt:      at,
		UpdatedAt:      at.Add(time.Minute),
	}
}

func addTask(t Task) func(*State) error {
	return func(s *State) error {
		s.Tasks = append(s.Tasks, t)
		return nil
	}
}

func stateFile(dir string) string {
	return filepath.Join(dir, "state.json")
}

func writeVersion2(t *testing.T, dir string) []byte {
	t.Helper()
	content := []byte(`{"version": 2, "workspaces": {}, "tasks": []}`)
	if err := os.WriteFile(stateFile(dir), content, 0o644); err != nil {
		t.Fatal(err)
	}
	return content
}

func waitFor(t *testing.T, ch <-chan error, what string) {
	t.Helper()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: timed out", what)
	}
}

func TestStoreLoadEmptyDir(t *testing.T) {
	s := NewStore(t.TempDir())
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != StateVersion || StateVersion != 1 {
		t.Errorf("version = %d, StateVersion = %d, want 1", got.Version, StateVersion)
	}
	if got.Workspaces == nil || len(got.Workspaces) != 0 {
		t.Errorf("workspaces = %#v, want non-nil empty map", got.Workspaces)
	}
	if len(got.Tasks) != 0 {
		t.Errorf("tasks = %+v, want none", got.Tasks)
	}
}

func TestStoreLoadMissingDirDoesNotCreateIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "multiroot")
	if _, err := NewStore(dir).Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("Load created %s (stat err = %v)", dir, err)
	}
}

func TestStoreUpdateCreatesDirAndPersists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "multiroot")
	want := sampleTask("aaaa1111")
	err := NewStore(dir).Update(func(s *State) error {
		s.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		s.Tasks = append(s.Tasks, want)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := NewStore(dir).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != StateVersion {
		t.Errorf("version = %d, want %d", got.Version, StateVersion)
	}
	if ws := got.Workspaces["shop"]; ws.HerdrWorkspaceID != "w1" {
		t.Errorf("workspaces = %+v", got.Workspaces)
	}
	if len(got.Tasks) != 1 {
		t.Fatalf("tasks = %+v, want 1", got.Tasks)
	}
	g := got.Tasks[0]
	if !reflect.DeepEqual(g.Base, want.Base) || !reflect.DeepEqual(g.Dirs, want.Dirs) || g.Herdr != want.Herdr {
		t.Errorf("task = %+v, want %+v", g, want)
	}
	if !g.CreatedAt.Equal(want.CreatedAt) || !g.UpdatedAt.Equal(want.UpdatedAt) {
		t.Errorf("timestamps = %v / %v, want %v / %v", g.CreatedAt, g.UpdatedAt, want.CreatedAt, want.UpdatedAt)
	}
	if g.ID != want.ID || g.Workspace != want.Workspace || g.Name != want.Name || g.Agent != want.Agent ||
		g.Isolated != want.Isolated || g.Branch != want.Branch || g.AgentSessionID != want.AgentSessionID {
		t.Errorf("task = %+v, want %+v", g, want)
	}
}

func TestStoreUpdateSeesPreviousState(t *testing.T) {
	s := NewStore(t.TempDir())
	for _, id := range []string{"aaaa1111", "bbbb2222"} {
		if err := s.Update(addTask(sampleTask(id))); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tasks) != 2 || got.Tasks[0].ID != "aaaa1111" || got.Tasks[1].ID != "bbbb2222" {
		t.Errorf("tasks = %+v", got.Tasks)
	}
}

func TestStoreFileHasVersion(t *testing.T) {
	dir := t.TempDir()
	if err := NewStore(dir).Update(addTask(sampleTask("aaaa1111"))); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(stateFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`"version":\s*1\b`).Match(b) {
		t.Errorf("state.json lacks version 1:\n%s", b)
	}
}

func TestStoreWritesEmptyTaskList(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := s.Update(addTask(sampleTask("aaaa1111"))); err != nil {
		t.Fatal(err)
	}
	err := s.Update(func(st *State) error {
		st.Tasks = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(stateFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"tasks": []`) {
		t.Fatalf("state.json = %s, want an empty tasks array", b)
	}
}

func TestStoreUpdateErrorWritesNothing(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := s.Update(addTask(sampleTask("aaaa1111"))); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(stateFile(dir))
	if err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	err = s.Update(func(st *State) error {
		st.Tasks = append(st.Tasks, sampleTask("bbbb2222"))
		st.Workspaces["x"] = WorkspaceState{HerdrWorkspaceID: "w9"}
		return fmt.Errorf("wrapped: %w", boom)
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want errors.Is boom", err)
	}

	after, err := os.ReadFile(stateFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("state.json changed:\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestStoreUpdateErrorOnEmptyDirCreatesNoState(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("boom")
	if err := NewStore(dir).Update(func(*State) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if _, err := os.Stat(stateFile(dir)); !os.IsNotExist(err) {
		t.Errorf("state.json exists after failed update (stat err = %v)", err)
	}
}

func TestStoreUnsupportedVersion(t *testing.T) {
	dir := t.TempDir()
	content := writeVersion2(t, dir)
	s := NewStore(dir)

	if _, err := s.Load(); !errors.Is(err, ErrUnsupportedVersion) {
		t.Errorf("Load err = %v, want ErrUnsupportedVersion", err)
	}

	called := false
	err := s.Update(func(*State) error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrUnsupportedVersion) {
		t.Errorf("Update err = %v, want ErrUnsupportedVersion", err)
	}
	if called {
		t.Error("Update called fn despite unsupported version")
	}

	after, err := os.ReadFile(stateFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(content) {
		t.Errorf("state.json overwritten: %s", after)
	}
}

func TestStoreLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	for i := 0; i < 5; i++ {
		if err := s.Update(addTask(sampleTask(fmt.Sprintf("%08d", i)))); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Update(func(*State) error { return errors.New("fail") })

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"state.json": true, "state.lock": true, "ops.lock": true}
	for _, e := range entries {
		if !allowed[e.Name()] {
			t.Errorf("unexpected file %q in state dir", e.Name())
		}
	}
	if !func() bool {
		for _, e := range entries {
			if e.Name() == "state.json" {
				return true
			}
		}
		return false
	}() {
		t.Error("state.json missing")
	}
}

func TestStoreUpdateWhileOpsLockHeld(t *testing.T) {
	s := NewStore(t.TempDir())
	unlock, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Update(addTask(sampleTask("aaaa1111"))) }()
	waitFor(t, done, "Update while ops lock held")
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

func TestStoreOpsLockBlocksSecondHolder(t *testing.T) {
	dir := t.TempDir()
	first, err := NewStore(dir).Lock()
	if err != nil {
		t.Fatal(err)
	}

	acquired := make(chan func() error, 1)
	errs := make(chan error, 1)
	go func() {
		unlock, err := NewStore(dir).Lock()
		if err != nil {
			errs <- err
			return
		}
		acquired <- unlock
	}()

	select {
	case <-acquired:
		t.Fatal("second Lock acquired while first still held")
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := first(); err != nil {
		t.Fatal(err)
	}

	select {
	case second := <-acquired:
		if err := second(); err != nil {
			t.Fatal(err)
		}
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("second Lock did not acquire after first unlock")
	}
}

func TestStoreOpsLockSameStoreBlocksSecondHolder(t *testing.T) {
	s := NewStore(t.TempDir())
	first, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan func() error, 1)
	go func() {
		unlock, err := s.Lock()
		if err != nil {
			close(acquired)
			return
		}
		acquired <- unlock
	}()

	select {
	case <-acquired:
		t.Fatal("second Lock acquired while first still held")
	case <-time.After(150 * time.Millisecond):
	}
	if err := first(); err != nil {
		t.Fatal(err)
	}
	select {
	case second := <-acquired:
		if second == nil {
			t.Fatal("second Lock failed")
		}
		if err := second(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second Lock did not acquire after first unlock")
	}
}

func TestStoreConcurrentGoroutines(t *testing.T) {
	const n = 20
	dir := t.TempDir()
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%08x", i)
		go func() {
			errs <- NewStore(dir).Update(addTask(sampleTask(id)))
		}()
	}
	for i := 0; i < n; i++ {
		waitFor(t, errs, "Update")
	}
	assertDistinctTasks(t, dir, n)
}

func TestStoreConcurrentChild(t *testing.T) {
	dir := os.Getenv(childDirEnv)
	if dir == "" {
		t.Skip("only runs as a child of TestStoreConcurrentProcesses")
	}
	if err := NewStore(dir).Update(addTask(sampleTask(NewID()))); err != nil {
		t.Fatal(err)
	}
}

func TestStoreConcurrentProcesses(t *testing.T) {
	const n = 5
	dir := t.TempDir()
	cmds := make([]*exec.Cmd, n)
	outs := make([]*strings.Builder, n)
	for i := range cmds {
		outs[i] = &strings.Builder{}
		cmds[i] = exec.Command(os.Args[0], "-test.run=^TestStoreConcurrentChild$")
		cmds[i].Env = append(os.Environ(), childDirEnv+"="+dir)
		cmds[i].Stdout = outs[i]
		cmds[i].Stderr = outs[i]
		if err := cmds[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Errorf("child %d: %v\n%s", i, err, outs[i])
		}
	}
	assertDistinctTasks(t, dir, n)
}

func assertDistinctTasks(t *testing.T, dir string, want int) {
	t.Helper()
	got, err := NewStore(dir).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tasks) != want {
		t.Fatalf("got %d tasks, want %d", len(got.Tasks), want)
	}
	seen := map[string]bool{}
	for _, tk := range got.Tasks {
		if seen[tk.ID] {
			t.Errorf("duplicate task %q", tk.ID)
		}
		seen[tk.ID] = true
	}
}

func TestStateFind(t *testing.T) {
	a := sampleTask("aaaa1111")
	b := sampleTask("bbbb2222")
	b.Workspace = "blog"
	b.Name = a.Name
	s := &State{Tasks: []Task{a, b}}

	tests := []struct {
		name      string
		workspace string
		task      string
		wantID    string
	}{
		{"match", "shop", a.Name, "aaaa1111"},
		{"same name other workspace", "blog", a.Name, "bbbb2222"},
		{"unknown task", "shop", "nope", ""},
		{"unknown workspace", "nope", a.Name, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := s.Find(tt.workspace, tt.task)
			if tt.wantID == "" {
				if got != nil {
					t.Fatalf("Find = %+v, want nil", got)
				}
				return
			}
			if got == nil || got.ID != tt.wantID {
				t.Fatalf("Find = %+v, want id %s", got, tt.wantID)
			}
		})
	}
}

func TestStateTasksIn(t *testing.T) {
	a := sampleTask("aaaa1111")
	b := sampleTask("bbbb2222")
	b.Workspace = "blog"
	c := sampleTask("cccc3333")
	s := &State{Tasks: []Task{a, b, c}}

	got := s.TasksIn("shop")
	if len(got) != 2 || got[0].ID != "aaaa1111" || got[1].ID != "cccc3333" {
		t.Errorf("TasksIn(shop) = %+v", got)
	}
	if got := s.TasksIn("nope"); len(got) != 0 {
		t.Errorf("TasksIn(nope) = %+v, want none", got)
	}
}

func TestNewID(t *testing.T) {
	format := regexp.MustCompile(`^[0-9a-f]{8}$`)
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		id := NewID()
		if !format.MatchString(id) {
			t.Fatalf("id %q is not 8 lowercase hex characters", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q after %d calls", id, i)
		}
		seen[id] = true
	}
}
