package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

func newRepo(t *testing.T, name string) string {
	t.Helper()
	return gitRepo(t, filepath.Join(t.TempDir(), name))
}

func TestValidName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"simple", "shop", true},
		{"digits and dashes", "shop-2-api", true},
		{"leading digit", "1shop", true},
		{"64 chars", strings.Repeat("a", 64), true},
		{"65 chars", strings.Repeat("a", 65), false},
		{"empty", "", false},
		{"uppercase", "Shop", false},
		{"space", "my shop", false},
		{"leading dash", "-shop", false},
		{"underscore", "my_shop", false},
		{"slash", "a/b", false},
		{"dot", "a.b", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidName(tt.in)
			if (err == nil) != tt.ok {
				t.Errorf("ValidName(%q) = %v, want ok=%v", tt.in, err, tt.ok)
			}
		})
	}
}

func TestExpandPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := []struct {
		in, want string
	}{
		{"~", home},
		{"~/code/shop", filepath.Join(home, "code", "shop")},
		{"/abs/path", "/abs/path"},
		{"relative/path", "relative/path"},
		{"a~b", "a~b"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ExpandPath(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("ExpandPath(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestRepo_DirAndDirName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := []struct {
		name     string
		repo     Repo
		wantDir  string
		wantName string
	}{
		{"basename", Repo{Path: "/srv/code/api"}, "/srv/code/api", "api"},
		{"explicit name", Repo{Path: "/srv/code/api", Name: "backend"}, "/srv/code/api", "backend"},
		{"tilde basename", Repo{Path: "~/code/web"}, filepath.Join(home, "code", "web"), "web"},
		{"tilde explicit name", Repo{Path: "~/code/web", Name: "ui"}, filepath.Join(home, "code", "web"), "ui"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := tt.repo.Dir()
			if err != nil {
				t.Fatal(err)
			}
			if dir != tt.wantDir {
				t.Errorf("Dir() = %q, want %q", dir, tt.wantDir)
			}
			if got := tt.repo.DirName(); got != tt.wantName {
				t.Errorf("DirName() = %q, want %q", got, tt.wantName)
			}
		})
	}
}

func TestWorkspace_Primary(t *testing.T) {
	w := Workspace{Repos: []Repo{{Path: "/a/one"}, {Path: "/a/two"}}}
	if got := w.Primary(); got.Path != "/a/one" {
		t.Errorf("Primary() = %+v, want first repo", got)
	}
}

func TestWorkspace_Validate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	api := gitRepo(t, filepath.Join(home, "code", "api"))
	web := newRepo(t, "web")
	other := newRepo(t, "api")
	plain := t.TempDir()
	missing := filepath.Join(t.TempDir(), "gone")

	tests := []struct {
		name    string
		w       Workspace
		wantErr []string
	}{
		{"valid absolute paths", Workspace{Name: "shop", Repos: []Repo{{Path: api}, {Path: web}}}, nil},
		{"valid tilde path", Workspace{Name: "shop", Repos: []Repo{{Path: "~/code/api"}}}, nil},
		{"explicit names resolve basename clash", Workspace{Name: "shop", Repos: []Repo{{Path: api}, {Path: other, Name: "api2"}}}, nil},
		{"bad slug uppercase", Workspace{Name: "Shop", Repos: []Repo{{Path: api}}}, []string{"Shop"}},
		{"bad slug space", Workspace{Name: "my shop", Repos: []Repo{{Path: api}}}, []string{"my shop"}},
		{"bad slug leading dash", Workspace{Name: "-shop", Repos: []Repo{{Path: api}}}, []string{"-shop"}},
		{"bad slug empty", Workspace{Name: "", Repos: []Repo{{Path: api}}}, []string{"name"}},
		{"bad slug 65 chars", Workspace{Name: strings.Repeat("a", 65), Repos: []Repo{{Path: api}}}, []string{strings.Repeat("a", 65)}},
		{"zero repos", Workspace{Name: "shop"}, []string{"repo"}},
		{"missing path", Workspace{Name: "shop", Repos: []Repo{{Path: api}, {Path: missing}}}, []string{missing}},
		{"non-git path", Workspace{Name: "shop", Repos: []Repo{{Path: plain}}}, []string{plain}},
		{"relative path", Workspace{Name: "shop", Repos: []Repo{{Path: "code/api"}}}, []string{"code/api"}},
		{"dot-relative path", Workspace{Name: "shop", Repos: []Repo{{Path: "./api"}}}, []string{"./api"}},
		{"duplicate basenames", Workspace{Name: "shop", Repos: []Repo{{Path: api}, {Path: other}}}, []string{"api"}},
		{"explicit name clashes with basename", Workspace{Name: "shop", Repos: []Repo{{Path: api}, {Path: web, Name: "api"}}}, []string{"api"}},
		{"duplicate explicit names", Workspace{Name: "shop", Repos: []Repo{{Path: api, Name: "x"}, {Path: web, Name: "x"}}}, []string{"x"}},
		{"repo name dot", Workspace{Name: "shop", Repos: []Repo{{Path: api, Name: "."}}}, []string{`"."`}},
		{"repo name dotdot", Workspace{Name: "shop", Repos: []Repo{{Path: api, Name: ".."}}}, []string{".."}},
		{"repo name with slash", Workspace{Name: "shop", Repos: []Repo{{Path: api, Name: "a/b"}}}, []string{"a/b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.w.Validate(context.Background())
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Validate() = nil, want error")
			}
			for _, s := range tt.wantErr {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not name %q", err, s)
				}
			}
		})
	}
}

func TestSlug(t *testing.T) {
	tests := map[string]string{
		"shop":        "shop",
		"My Shop_API": "my-shop-api",
		"--a..b--":    "a-b",
		"Ünïcode":     "n-code",
		"":            "",
	}
	for in, want := range tests {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckRepo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	api := gitRepo(t, filepath.Join(home, "code", "api"))
	sub := filepath.Join(api, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()
	missing := filepath.Join(t.TempDir(), "gone")

	tests := []struct {
		name    string
		r       Repo
		wantErr string
	}{
		{"absolute repo", Repo{Path: api}, ""},
		{"tilde repo", Repo{Path: "~/code/api"}, ""},
		{"subdirectory of a repo", Repo{Path: sub}, ""},
		{"missing path", Repo{Path: missing}, "does not exist"},
		{"non-git path", Repo{Path: plain}, "not a git repository"},
		{"relative path", Repo{Path: "code/api"}, "absolute"},
		{"bad repo name", Repo{Path: api, Name: "a/b"}, "a/b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckRepo(context.Background(), tt.r)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckRepo() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("CheckRepo() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestWorkspace_ValidateCopy(t *testing.T) {
	api := newRepo(t, "api")
	tests := []struct {
		entry string
		ok    bool
	}{
		{".env", true},
		{"./sub/.env", true},
		{"config/", true},
		{"a/../b", true},
		{"", false},
		{".", false},
		{"/etc/passwd", false},
		{"..", false},
		{"../other/.env", false},
		{"a/../../x", false},
	}
	for _, tt := range tests {
		t.Run(tt.entry, func(t *testing.T) {
			w := Workspace{Name: "shop", Repos: []Repo{{Path: api, Copy: []string{tt.entry}}}}
			err := w.Validate(context.Background())
			if tt.ok {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), api) || !strings.Contains(err.Error(), fmt.Sprintf("%q", tt.entry)) {
				t.Errorf("Validate() = %v, want an error naming %s and %q", err, api, tt.entry)
			}
		})
	}
}
