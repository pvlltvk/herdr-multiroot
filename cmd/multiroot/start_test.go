package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// isolateEnv writes workspace shop over one repo with a commit and makes
// every herdr call fail, so a start that gets past its checks shows up.
func isolateEnv(t *testing.T, isolate bool) {
	t.Helper()
	e := newTestEnv(t)
	repo := gitRepo(t, filepath.Join(t.TempDir(), "api"))
	if out, err := exec.Command("git", "-C", repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	body := "name = \"shop\"\nisolate = false\n[[repos]]\npath = \"" + repo + "\"\n"
	if isolate {
		body = strings.Replace(body, "isolate = false", "isolate = true", 1)
	}
	if err := os.MkdirAll(filepath.Dir(e.workspaceFile("shop")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.workspaceFile("shop"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeHerdrBin(t, `echo "herdr must not be called: $*" >&2; exit 2`)
}

func TestStartIsolateFlags(t *testing.T) {
	tests := []struct {
		name      string
		isolate   bool // the workspace's default
		args      []string
		wantInErr string
	}{
		{"both flags", false, []string{"--isolate", "--no-isolate"}, "no-isolate"},
		{"base without isolation", false, []string{"--base", "HEAD"}, "needs an isolated task"},
		{"no-isolate overrides the workspace", true, []string{"--no-isolate", "--base", "HEAD"}, "needs an isolated task"},
		{"workspace default isolates", true, []string{"--base", "nosuchref"}, "nosuchref does not name a commit"},
		{"isolate flag isolates", false, []string{"--isolate", "--base", "nosuchref"}, "nosuchref does not name a commit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateEnv(t, tt.isolate)
			_, _, err := runMultiroot(t, append([]string{"start", "shop", "t1"}, tt.args...)...)
			if err == nil || !strings.Contains(err.Error(), tt.wantInErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantInErr)
			}
			if strings.Contains(err.Error(), "herdr must not be called") {
				t.Fatalf("herdr was called: %v", err)
			}
		})
	}
}
