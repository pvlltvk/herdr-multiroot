package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStart_PassesTheBinaryAndStateDirToTheAdapter(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	ad := newFakeAdapter("claude")
	m, store := newStartManager(t, f, startWorkspace(), ad)
	m.Self = "/opt/multiroot"

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}
	if len(ad.specs) != 1 || ad.specs[0].Self != "/opt/multiroot" || ad.specs[0].StateDir != store.Dir() {
		t.Fatalf("specs = %+v, want Self /opt/multiroot and StateDir %s", ad.specs, store.Dir())
	}
}

func TestStart_WritesTheLaunchFilesBeforeTheAgentRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "claude-hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old hook\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startHandlers(t)
	var seen string
	paneRun := h["pane run"]
	h["pane run"] = func(args []string) ([]byte, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		seen = string(b)
		return paneRun(args)
	}
	f := &fakeHerdr{handlers: h}
	ad := newFakeAdapter("claude")
	ad.launch.Files = map[string][]byte{path: []byte("new hook\n")}
	m, _ := newStartManager(t, f, startWorkspace(), ad)

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}
	if seen != "new hook\n" {
		t.Fatalf("hooks file when the agent ran = %q, want the new content", seen)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("hooks file mode = %o, want 600", perm)
	}
}

func TestStart_ALaunchFileThatCannotBeWrittenCreatesNothing(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeHerdr{handlers: startHandlers(t)}
	ad := newFakeAdapter("claude")
	ad.launch.Files = map[string][]byte{filepath.Join(blocker, "claude-hooks.json"): []byte("{}")}
	m, store := newStartManager(t, f, startWorkspace(), ad)
	before := loadState(t, store)

	_, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err == nil || !strings.Contains(err.Error(), "claude-hooks.json") {
		t.Fatalf("err = %v, want the write failure naming the file", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}
