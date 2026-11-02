package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func storeDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "workspaces")
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestStore_CreateGet_RoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	gitRepo(t, filepath.Join(home, "code", "api"))
	web := newRepo(t, "web")
	dir := storeDir(t)
	s := NewStore(dir)

	in := Workspace{
		Name:         "shop",
		DefaultAgent: "codex",
		Isolate:      true,
		Notes:        "/notes/shop.md",
		Env:          map[string]string{"FOO": "bar"},
		Repos: []Repo{
			{Path: "~/code/api", Copy: []string{".env"}, Setup: []string{"make deps"}},
			{Path: web, Name: "frontend"},
		},
	}
	if err := s.Create(context.Background(), in); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Errorf("Get() = %+v, want %+v", got, in)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "shop.toml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"~/code/api"`) {
		t.Errorf("file does not keep ~ path as written:\n%s", text)
	}
	if strings.Contains(text, home) {
		t.Errorf("file contains expanded home %q:\n%s", home, text)
	}
	if strings.Index(text, "~/code/api") > strings.Index(text, web) {
		t.Errorf("repos not written in order:\n%s", text)
	}

	d, err := got.Repos[0].Dir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "code", "api"); d != want {
		t.Errorf("Dir() = %q, want %q", d, want)
	}
	if got.Primary().Path != "~/code/api" {
		t.Errorf("Primary() = %+v", got.Primary())
	}
}

func TestStore_Create_DefaultAgent(t *testing.T) {
	repo := newRepo(t, "api")
	dir := storeDir(t)
	s := NewStore(dir)
	if err := s.Create(context.Background(), Workspace{Name: "shop", Repos: []Repo{{Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultAgent != "claude" {
		t.Errorf("DefaultAgent = %q, want claude", got.DefaultAgent)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "shop.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"claude"`) {
		t.Errorf("file does not store the default agent:\n%s", raw)
	}
}

func TestStore_Create_CreatesDir(t *testing.T) {
	repo := newRepo(t, "api")
	dir := filepath.Join(t.TempDir(), "a", "b", "workspaces")
	if err := NewStore(dir).Create(context.Background(), Workspace{Name: "shop", Repos: []Repo{{Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "shop.toml")); err != nil {
		t.Error(err)
	}
}

func TestStore_Create_DuplicateName(t *testing.T) {
	repo := newRepo(t, "api")
	other := newRepo(t, "web")
	dir := storeDir(t)
	s := NewStore(dir)
	ctx := context.Background()
	if err := s.Create(ctx, Workspace{Name: "shop", Repos: []Repo{{Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "shop.toml")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	err = s.Create(ctx, Workspace{Name: "shop", Repos: []Repo{{Path: other}}})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("Create() = %v, want ErrExists", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("existing file changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestStore_Create_InvalidWritesNothing(t *testing.T) {
	repo := newRepo(t, "api")
	same := newRepo(t, "api")
	plain := t.TempDir()
	missing := filepath.Join(t.TempDir(), "gone")
	tests := []struct {
		name string
		w    Workspace
	}{
		{"bad slug", Workspace{Name: "Bad Name", Repos: []Repo{{Path: repo}}}},
		{"missing path", Workspace{Name: "shop", Repos: []Repo{{Path: missing}}}},
		{"non-git path", Workspace{Name: "shop", Repos: []Repo{{Path: plain}}}},
		{"duplicate basenames", Workspace{Name: "shop", Repos: []Repo{{Path: repo}, {Path: same}}}},
		{"relative path", Workspace{Name: "shop", Repos: []Repo{{Path: "api"}}}},
		{"invalid repo name", Workspace{Name: "shop", Repos: []Repo{{Path: repo, Name: "a/b"}}}},
		{"zero repos", Workspace{Name: "shop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := storeDir(t)
			if err := NewStore(dir).Create(context.Background(), tt.w); err == nil {
				t.Fatal("Create() = nil, want error")
			}
			if files := listDir(t, dir); len(files) != 0 {
				t.Errorf("files written: %q", files)
			}
		})
	}
}

func TestStore_Get_NotFound(t *testing.T) {
	_, err := NewStore(storeDir(t)).Get("nope")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() = %v, want ErrNotFound", err)
	}
}

func TestStore_RejectsFileWithoutRepos(t *testing.T) {
	dir := storeDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "shop.toml")
	if err := os.WriteFile(file, []byte("name = \"shop\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewStore(dir)
	if _, err := s.Get("shop"); err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("Get() = %v, want an error naming %s", err, file)
	}
	if _, err := s.List(); err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("List() = %v, want an error naming %s", err, file)
	}
}

func TestStore_Remove(t *testing.T) {
	repo := newRepo(t, "api")
	dir := storeDir(t)
	s := NewStore(dir)
	if err := s.Create(context.Background(), Workspace{Name: "shop", Repos: []Repo{{Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("shop"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() after Remove = %v, want ErrNotFound", err)
	}
	if files := listDir(t, dir); len(files) != 0 {
		t.Errorf("files left: %q", files)
	}
}

func TestStore_Remove_NotFound(t *testing.T) {
	if err := NewStore(storeDir(t)).Remove("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Remove() = %v, want ErrNotFound", err)
	}
}

func TestStore_List(t *testing.T) {
	repo := newRepo(t, "api")
	s := NewStore(storeDir(t))
	ctx := context.Background()
	for _, name := range []string{"zeta", "alpha", "mid"} {
		if err := s.Create(ctx, Workspace{Name: name, Repos: []Repo{{Path: repo}}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, w := range got {
		names = append(names, w.Name)
	}
	if want := []string{"alpha", "mid", "zeta"}; !reflect.DeepEqual(names, want) {
		t.Errorf("List() names = %q, want %q", names, want)
	}
}

func TestStore_List_MissingDir(t *testing.T) {
	got, err := NewStore(storeDir(t)).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("List() = %+v, want empty", got)
	}
}

func TestStore_RejectsBadCopyOnLoad(t *testing.T) {
	dir := storeDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name = \"shop\"\n[[repos]]\npath = \"/src/api\"\ncopy = [\"../secrets\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "shop.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewStore(dir)
	if _, err := s.Get("shop"); err == nil || !strings.Contains(err.Error(), "../secrets") {
		t.Errorf("Get() = %v, want an error naming ../secrets", err)
	}
	if _, err := s.List(); err == nil || !strings.Contains(err.Error(), "../secrets") {
		t.Errorf("List() = %v, want an error naming ../secrets", err)
	}
}
