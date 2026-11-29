package ui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestContextDir(t *testing.T) {
	cwd := func() (string, error) { return "/work/cwd", nil }
	env := func(json string) func(string) string {
		return func(k string) string {
			if k == "HERDR_PLUGIN_CONTEXT_JSON" {
				return json
			}
			return ""
		}
	}
	tests := []struct {
		name string
		json string
		want string
	}{
		{"focused pane cwd", `{"workspace_id":"w1","focused_pane_cwd":"/src/shop/pkg"}`, "/src/shop/pkg"},
		{"no context", "", "/work/cwd"},
		{"garbage", "{not json", "/work/cwd"},
		{"no focused pane", `{"workspace_id":"w1"}`, "/work/cwd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ContextDir(env(tt.json), cwd); got != tt.want {
				t.Errorf("ContextDir() = %q, want %q", got, tt.want)
			}
		})
	}
	failing := func() (string, error) { return "", errors.New("gone") }
	if got := ContextDir(env(""), failing); got != "" {
		t.Errorf("ContextDir() without cwd = %q, want empty", got)
	}
}

func TestResolvePath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/abs/path/", "/abs/path"},
		{"~", "/home/me"},
		{"~/src/api", "/home/me/src/api"},
		{"api", "/base/dir/api"},
		{"../other", "/base/other"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := resolvePath(tt.in, "/base/dir", "/home/me"); got != tt.want {
			t.Errorf("resolvePath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDisplayPath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/home/me", "~"},
		{"/home/me/src/api", "~/src/api"},
		{"/home/meow/x", "/home/meow/x"},
		{"/srv/repo", "/srv/repo"},
	}
	for _, tt := range tests {
		if got := displayPath(tt.in, "/home/me"); got != tt.want {
			t.Errorf("displayPath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDisplayPathHomeBehindSymlink(t *testing.T) {
	// git reports fully resolved paths; macOS's temp dir is itself a symlink.
	target, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ in, want string }{
		{target, "~"},
		{filepath.Join(target, "src", "api"), "~/src/api"},
		{filepath.Join(link, "src", "api"), "~/src/api"},
		{target + "x/src", target + "x/src"},
	}
	for _, tt := range tests {
		if got := displayPath(tt.in, link); got != tt.want {
			t.Errorf("displayPath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDisplayPathPlainHomeSkipsResolving(t *testing.T) {
	resolved := 0
	orig := evalSymlinks
	evalSymlinks = func(p string) (string, error) {
		resolved++
		return orig(p)
	}
	t.Cleanup(func() { evalSymlinks = orig })

	for _, in := range []string{"/home/me", "/home/me/src/api"} {
		displayPath(in, "/home/me")
	}
	if resolved != 0 {
		t.Errorf("home resolved %d times for paths under its plain spelling, want 0", resolved)
	}
	if got := displayPath("/srv/repo", "/home/me"); got != "/srv/repo" || resolved != 1 {
		t.Errorf("displayPath(/srv/repo) = %q after %d resolves, want /srv/repo after 1", got, resolved)
	}
}

func completeTree(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	for _, d := range []string{"src/shop-api", "src/shop-web", "src/.hidden", "src/infra"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"src/shop-notes.txt", "src/shop.code-workspace"} {
		if err := os.WriteFile(filepath.Join(home, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, "src", "infra"), filepath.Join(home, "src", "shop-link")); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestCompletePath(t *testing.T) {
	home := completeTree(t)
	src := filepath.Join(home, "src")
	tests := []struct {
		name     string
		input    string
		base     string
		wantFile func(string) bool
		want     []string
	}{
		{"tilde prefix", "~/src/sh", home, nil, []string{"~/src/shop-api/", "~/src/shop-link/", "~/src/shop-web/"}},
		{"absolute prefix", src + "/shop-w", home, nil, []string{src + "/shop-web/"}},
		{"relative to base", "shop-a", src, nil, []string{"shop-api/"}},
		{"whole dir", "~/src/", home, nil, []string{"~/src/infra/", "~/src/shop-api/", "~/src/shop-link/", "~/src/shop-web/"}},
		{"dot entries when typed", "~/src/.", home, nil, []string{"~/src/.hidden/"}},
		{"code-workspace files", "~/src/shop", home, isCodeWorkspaceFile, []string{"~/src/shop-api/", "~/src/shop-link/", "~/src/shop-web/", "~/src/shop.code-workspace"}},
		{"bare tilde", "~", home, nil, []string{"~/"}},
		{"missing dir", "~/nope/x", home, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := completePath(tt.input, tt.base, home, tt.wantFile)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("completePath(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestContextWorkspaceID(t *testing.T) {
	for json, want := range map[string]string{
		`{"workspace_id":"w3","focused_pane_cwd":"/src"}`: "w3",
		"":          "",
		"{not json": "",
		`{}`:        "",
	} {
		got := ContextWorkspaceID(func(k string) string {
			if k == "HERDR_PLUGIN_CONTEXT_JSON" {
				return json
			}
			return ""
		})
		if got != want {
			t.Errorf("ContextWorkspaceID(%q) = %q, want %q", json, got, want)
		}
	}
}

func TestContextTabID(t *testing.T) {
	for json, want := range map[string]string{
		`{"workspace_id":"w3","tab_id":"w3:t2","focused_pane_id":"w3:p4"}`: "w3:t2",
		"":          "",
		"{not json": "",
		`{}`:        "",
	} {
		got := ContextTabID(func(k string) string {
			if k == "HERDR_PLUGIN_CONTEXT_JSON" {
				return json
			}
			return ""
		})
		if got != want {
			t.Errorf("ContextTabID(%q) = %q, want %q", json, got, want)
		}
	}
}
