package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sessionFixture(t *testing.T) (*Manager, *Store, Task) {
	t.Helper()
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	task := sampleTask("aaaa1111")
	task.AgentSessionID = ""
	seedTasks(t, store, task)
	return m, store, task
}

func reportFor(task Task) SessionReport {
	return SessionReport{
		Agent:      "claude",
		TaskID:     task.ID,
		PaneID:     task.Herdr.PaneID,
		SessionID:  "sess-new",
		Cwd:        task.Dirs[0],
		Transcript: "/home/u/.claude/projects/x/sess-new.jsonl",
	}
}

func storedTask(t *testing.T, s *Store, id string) Task {
	t.Helper()
	for _, got := range loadState(t, s).Tasks {
		if got.ID == id {
			return got
		}
	}
	t.Fatalf("task %s not in state", id)
	return Task{}
}

func TestRecordSession_StoresSessionID_WhenReportMatchesTask(t *testing.T) {
	m, store, task := sessionFixture(t)

	if err := m.RecordSession(context.Background(), reportFor(task)); err != nil {
		t.Fatal(err)
	}
	got := storedTask(t, store, task.ID)
	if got.AgentSessionID != "sess-new" {
		t.Fatalf("AgentSessionID = %q, want sess-new", got.AgentSessionID)
	}
	if !got.UpdatedAt.Equal(startNow) {
		t.Fatalf("UpdatedAt = %v, want %v", got.UpdatedAt, startNow)
	}
}

func TestRecordSession_ReplacesEarlierID_WhenReportedAgain(t *testing.T) {
	m, store, task := sessionFixture(t)
	r := reportFor(task)
	r.SessionID = "sess-first"
	if err := m.RecordSession(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	r.SessionID = "sess-second"
	if err := m.RecordSession(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := storedTask(t, store, task.ID).AgentSessionID; got != "sess-second" {
		t.Fatalf("AgentSessionID = %q, want sess-second", got)
	}
}

func TestRecordSession_Ignores(t *testing.T) {
	home := t.TempDir()
	tests := []struct {
		name   string
		mutate func(r *SessionReport)
	}{
		{"unknown task", func(r *SessionReport) { r.TaskID = "ffffffff" }},
		{"other agent", func(r *SessionReport) { r.Agent = "codex" }},
		{"stale pane", func(r *SessionReport) { r.PaneID = "w1:p9" }},
		{"empty transcript", func(r *SessionReport) { r.Transcript = "" }},
		{"foreign cwd", func(r *SessionReport) { r.Cwd = filepath.Join(home, ".codex", "memories") }},
		{"empty session id", func(r *SessionReport) { r.SessionID = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, store, task := sessionFixture(t)
			before := loadState(t, store)
			r := reportFor(task)
			tt.mutate(&r)

			err := m.RecordSession(context.Background(), r)
			if !errors.Is(err, ErrSessionIgnored) {
				t.Fatalf("err = %v, want ErrSessionIgnored", err)
			}
			assertStateUnchanged(t, store, before)
		})
	}
}

func TestRecordSession_StoresSessionID_WhenCwdIsUncleanPath(t *testing.T) {
	m, store, task := sessionFixture(t)
	r := reportFor(task)
	r.Cwd = task.Dirs[0] + "/sub/.."

	if err := m.RecordSession(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := storedTask(t, store, task.ID).AgentSessionID; got != "sess-new" {
		t.Fatalf("AgentSessionID = %q, want sess-new", got)
	}
}

func TestRecordSession_StoresSessionID_WhenCwdIsSymlinkToPrimaryDir(t *testing.T) {
	m, store, task := sessionFixture(t)
	base := t.TempDir()
	target := filepath.Join(base, "target")
	link := filepath.Join(base, "link")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	err := store.Update(func(st *State) error {
		st.Tasks[0].Dirs = []string{target}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r := reportFor(task)
	r.Cwd = link

	if err := m.RecordSession(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := storedTask(t, store, task.ID).AgentSessionID; got != "sess-new" {
		t.Fatalf("AgentSessionID = %q, want sess-new", got)
	}
}

func TestRecordSession_WaitsForOpsLock_ThenStoresTaskSavedUnderIt(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	task := sampleTask("aaaa1111")
	task.AgentSessionID = ""

	unlock, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- m.RecordSession(context.Background(), reportFor(task)) }()

	select {
	case err := <-done:
		_ = unlock()
		t.Fatalf("RecordSession returned %v while the ops lock was held", err)
	case <-time.After(200 * time.Millisecond):
	}
	seedTasks(t, store, task)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RecordSession did not return after the ops lock was released")
	}
	if got := storedTask(t, store, task.ID).AgentSessionID; got != "sess-new" {
		t.Fatalf("AgentSessionID = %q, want sess-new", got)
	}
}

func TestStart_HoldsSessionReportUntilTaskIsStored(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	a := newFakeAdapter("claude")
	m, store := newStartManager(t, f, startWorkspace(), a)
	const paneID = "w1:p2" // root pane of the tab-create.json fixture

	done := make(chan error, 1)
	returnedEarly := false
	f.handlers["pane run"] = func([]string) ([]byte, error) {
		spec := a.specs[0]
		go func() {
			done <- m.RecordSession(context.Background(), SessionReport{
				Agent:      "claude",
				TaskID:     spec.TaskID,
				PaneID:     paneID,
				SessionID:  "sess-early",
				Cwd:        spec.Dirs[0],
				Transcript: "/home/u/.claude/projects/x/sess-early.jsonl",
			})
		}()
		select {
		case err := <-done:
			returnedEarly = true
			t.Logf("RecordSession returned %v while Start still ran", err)
		case <-time.After(200 * time.Millisecond):
		}
		return herdrFixture(t, "tab-focus.json"), nil
	}

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if returnedEarly {
		t.Fatal("RecordSession returned before Start finished storing the task")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RecordSession = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RecordSession did not return after Start returned")
	}
	if got := storedTask(t, store, res.Task.ID).AgentSessionID; got != "sess-early" {
		t.Fatalf("AgentSessionID = %q, want sess-early", got)
	}
}

func TestRecordSession_StoresSessionID_WhenIDHasAgentFormat(t *testing.T) {
	ids := []string{
		"1a625132-b201-4073-92fd-a48853b592ba",
		"01a1daf4-2b6e-7742-bd4f-6fff6474710a",
		"fake-123",
		"a",
		"A_b-9",
		strings.Repeat("a", 128),
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			m, store, task := sessionFixture(t)
			r := reportFor(task)
			r.SessionID = id

			if err := m.RecordSession(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			if got := storedTask(t, store, task.ID).AgentSessionID; got != id {
				t.Fatalf("AgentSessionID = %q, want %q", got, id)
			}
		})
	}
}

func TestRecordSession_Ignores_WhenIDIsNotAnAgentSessionID(t *testing.T) {
	ids := map[string]string{
		"an option":            "--dangerously-skip-permissions",
		"a short option":       "-cx=1",
		"a space":              "a b",
		"a control character":  "abc\x03",
		"a newline":            "abc\n",
		"a slash":              "a/b",
		"an apostrophe":        "x'y",
		"a leading underscore": "_abc",
		"129 characters":       strings.Repeat("a", 129),
	}
	for name, id := range ids {
		t.Run(name, func(t *testing.T) {
			m, store, task := sessionFixture(t)
			before := loadState(t, store)
			r := reportFor(task)
			r.SessionID = id

			err := m.RecordSession(context.Background(), r)

			if !errors.Is(err, ErrSessionIgnored) {
				t.Fatalf("err = %v, want ErrSessionIgnored", err)
			}
			assertStateUnchanged(t, store, before)
		})
	}
}

func TestRecordSession_StoresTranscript_WhenReportMatchesTask(t *testing.T) {
	m, store, task := sessionFixture(t)

	if err := m.RecordSession(context.Background(), reportFor(task)); err != nil {
		t.Fatal(err)
	}

	got := storedTask(t, store, task.ID)
	if got.AgentTranscript != "/home/u/.claude/projects/x/sess-new.jsonl" {
		t.Fatalf("AgentTranscript = %q, want the reported transcript", got.AgentTranscript)
	}
}

func TestRecordSession_ReplacesEarlierTranscript_WhenReportedAgain(t *testing.T) {
	m, store, task := sessionFixture(t)
	r := reportFor(task)
	r.SessionID, r.Transcript = "sess-first", "/home/u/.claude/projects/x/sess-first.jsonl"
	if err := m.RecordSession(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	r.SessionID, r.Transcript = "sess-second", "/home/u/.claude/projects/x/sess-second.jsonl"
	if err := m.RecordSession(context.Background(), r); err != nil {
		t.Fatal(err)
	}

	got := storedTask(t, store, task.ID)
	if got.AgentSessionID != "sess-second" || got.AgentTranscript != "/home/u/.claude/projects/x/sess-second.jsonl" {
		t.Fatalf("session = %q, transcript = %q, want the second report's pair", got.AgentSessionID, got.AgentTranscript)
	}
}

func TestRecordSession_KeepsEarlierPair_WhenLaterReportIsIgnored(t *testing.T) {
	m, store, task := sessionFixture(t)
	if err := m.RecordSession(context.Background(), reportFor(task)); err != nil {
		t.Fatal(err)
	}
	r := reportFor(task)
	r.SessionID, r.PaneID = "sess-stale", "w1:p9"

	err := m.RecordSession(context.Background(), r)

	if !errors.Is(err, ErrSessionIgnored) {
		t.Fatalf("err = %v, want ErrSessionIgnored", err)
	}
	got := storedTask(t, store, task.ID)
	if got.AgentSessionID != "sess-new" || got.AgentTranscript != "/home/u/.claude/projects/x/sess-new.jsonl" {
		t.Fatalf("session = %q, transcript = %q, want the first report's pair", got.AgentSessionID, got.AgentTranscript)
	}
}
