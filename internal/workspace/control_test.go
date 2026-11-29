package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

type badField struct {
	name  string
	field string
	value string
	build func(ok string) Workspace
	// want replaces the quoted value as the third text the error must hold,
	// and hidden is text it must not: a value that may be a secret.
	want   string
	hidden string
}

func (b badField) wantInError(t *testing.T, err error, where string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s = nil, want an error naming %s with %q", where, b.field, b.value)
	}
	msg := strings.ToLower(err.Error())
	quoted := strings.ToLower(fmt.Sprintf("%q", b.value))
	if b.want != "" {
		quoted = strings.ToLower(b.want)
	}
	for _, want := range []string{"shop", b.field, quoted} {
		if !strings.Contains(msg, want) {
			t.Errorf("%s = %q, want it to contain %q", where, err, want)
		}
	}
	if b.hidden != "" && strings.Contains(msg, strings.ToLower(b.hidden)) {
		t.Errorf("%s = %q, want it not to contain %q", where, err, b.hidden)
	}
}

func repoWith(f func(r *Repo)) func(ok string) Workspace {
	return func(ok string) Workspace {
		r := Repo{Path: ok}
		f(&r)
		return Workspace{Name: "shop", Repos: []Repo{r}}
	}
}

func envWith(k, v string) func(ok string) Workspace {
	return func(ok string) Workspace {
		return Workspace{Name: "shop", Env: map[string]string{k: v}, Repos: []Repo{{Path: ok}}}
	}
}

func badFields(t *testing.T) []badField {
	t.Helper()
	list := []badField{
		{name: "notes newline", field: "notes", value: "see\nthis", build: func(ok string) Workspace {
			return Workspace{Name: "shop", Notes: "see\nthis", Repos: []Repo{{Path: ok}}}
		}},
		{name: "notes escape", field: "notes", value: "a\x1bb", build: func(ok string) Workspace {
			return Workspace{Name: "shop", Notes: "a\x1bb", Repos: []Repo{{Path: ok}}}
		}},
	}
	for _, n := range []string{"notes.md", "./notes.md", "../notes.md", "docs/notes.md"} {
		list = append(list, badField{name: "relative notes " + n, field: "notes", value: n, want: "notes", build: func(ok string) Workspace {
			return Workspace{Name: "shop", Notes: n, Repos: []Repo{{Path: ok}}}
		}})
	}
	for _, a := range []string{"cla\nude", "a\x1bb", "co\tdex", "x\x7f"} {
		list = append(list, badField{name: fmt.Sprintf("default agent %q", a), field: "default_agent", value: a, want: "default_agent", build: func(ok string) Workspace {
			return Workspace{Name: "shop", DefaultAgent: a, Repos: []Repo{{Path: ok}}}
		}})
	}
	for _, c := range []struct{ name, s string }{
		{"etx", "a\x03b"},
		{"tab", "a\tb"},
		{"cr", "a\rb"},
		{"newline", "a\nb"},
		{"escape", "a\x1bb"},
		{"del", "a\x7fb"},
		{"c1 next line", "a\u0085b"},
	} {
		list = append(list,
			badField{name: "repo name " + c.name, field: "name", value: c.s, build: repoWith(func(r *Repo) { r.Name = c.s })},
			badField{name: "copy " + c.name, field: "copy", value: c.s, build: repoWith(func(r *Repo) { r.Copy = []string{c.s} })},
		)
	}
	for _, s := range []string{"a\x03b", "a\tb", "a\nb", "a\x7fb"} {
		list = append(list, badField{name: fmt.Sprintf("path %q", s), field: "path", value: "ok" + s, build: func(ok string) Workspace {
			return Workspace{Name: "shop", Repos: []Repo{{Path: filepath.Join(filepath.Dir(ok), "ok"+s)}}}
		}})
	}
	for _, k := range []string{"", "BAD KEY", "1ABC", "A-B", "A=B", "A\nB", "Ä", "A.B"} {
		list = append(list, badField{name: fmt.Sprintf("env key %q", k), field: "env", value: k, build: envWith(k, "v")})
	}
	for _, k := range []string{
		"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME",
		"HERDR_SOCKET_PATH", "HERDR_ENV", "HERDR_", "MULTIROOT_TASK_ID", "MULTIROOT_",
	} {
		list = append(list, badField{name: "reserved env key " + k, field: "env", value: k, build: envWith(k, "v")})
	}
	list = append(list,
		badField{
			name: "env value NUL", field: "env", value: "s3cr3t-tok\x00en", want: "env TOKEN",
			hidden: "s3cr3t-tok", build: envWith("TOKEN", "s3cr3t-tok\x00en"),
		},
		badField{
			name: "setup line NUL", field: "setup", value: "make\x00 s3cr3t-deps", want: "line 2",
			hidden: "s3cr3t-deps", build: repoWith(func(r *Repo) { r.Setup = []string{"true", "make\x00 s3cr3t-deps"} }),
		},
	)
	return list
}

func writeWorkspaceFile(t *testing.T, dir, stem string, w Workspace) {
	t.Helper()
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(w); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, stem+".toml"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func realRepoFor(t *testing.T, b badField) string {
	t.Helper()
	root := t.TempDir()
	if b.field == "path" {
		return gitRepo(t, filepath.Join(root, "ok"))
	}
	return gitRepo(t, filepath.Join(root, "api"))
}

func TestValidate_RefusesControlCharactersAndBadEnv(t *testing.T) {
	for _, b := range badFields(t) {
		t.Run(b.name, func(t *testing.T) {
			ok := realRepoFor(t, b)
			err := b.build(ok).Validate(context.Background())
			b.wantInError(t, err, "Validate()")
		})
	}
}

func TestCheckRepo_RefusesControlCharacters(t *testing.T) {
	for _, b := range badFields(t) {
		if b.field != "path" && b.field != "name" && b.field != "copy" && b.field != "setup" {
			continue
		}
		t.Run(b.name, func(t *testing.T) {
			ok := realRepoFor(t, b)
			w := b.build(ok)
			if err := CheckRepo(context.Background(), w.Repos[0]); err == nil || !strings.Contains(strings.ToLower(err.Error()), b.field) {
				t.Errorf("CheckRepo() = %v, want an error naming %s", err, b.field)
			}
		})
	}
}

func TestStore_Load_RefusesControlCharactersAndBadEnv(t *testing.T) {
	for _, b := range badFields(t) {
		t.Run(b.name, func(t *testing.T) {
			dir := storeDir(t)
			writeWorkspaceFile(t, dir, "shop", b.build(realRepoFor(t, b)))
			s := NewStore(dir)
			_, err := s.Get("shop")
			b.wantInError(t, err, "Get()")
			if err != nil && !strings.Contains(err.Error(), filepath.Join(dir, "shop.toml")) {
				t.Errorf("Get() = %q, want it to name the file", err)
			}
			_, err = s.List()
			b.wantInError(t, err, "List()")
		})
	}
}

func TestStore_Create_RefusesControlCharactersAndBadEnv(t *testing.T) {
	for _, b := range badFields(t) {
		t.Run(b.name, func(t *testing.T) {
			dir := storeDir(t)
			err := NewStore(dir).Create(context.Background(), b.build(realRepoFor(t, b)))
			b.wantInError(t, err, "Create()")
			if files := listDir(t, dir); len(files) != 0 {
				t.Errorf("files written: %q", files)
			}
		})
	}
}

func TestStore_Update_RefusesControlCharactersAndBadEnv(t *testing.T) {
	for _, b := range badFields(t) {
		t.Run(b.name, func(t *testing.T) {
			s := NewStore(storeDir(t))
			ok := realRepoFor(t, b)
			createWorkspaces(t, s, Workspace{Name: "shop", Repos: []Repo{{Path: ok}}})
			before := readFiles(t, s.dir)

			err := s.Update(context.Background(), "shop", b.build(ok))
			b.wantInError(t, err, "Update()")
			if after := readFiles(t, s.dir); !reflect.DeepEqual(after, before) {
				t.Errorf("files changed:\nbefore: %q\nafter:  %q", before, after)
			}
		})
	}
}

func TestValidate_AcceptsControlCharactersInEnvValuesAndSetupLines(t *testing.T) {
	api := newRepo(t, "api")
	w := Workspace{
		Name: "shop",
		Env: map[string]string{
			"TOKEN":      "a\tb\nc\r\x1bd\x7fe\u0085f",
			"lower_case": "v",
			"_UNDER":     "v",
			"HOME2":      "v",
			"HERDR":      "v",
			"MULTIROOT":  "v",
			"XDG_CACHE":  "v",
		},
		Repos: []Repo{{Path: api, Setup: []string{"make\tdeps", "echo a\rb", "printf '\x1b[0m'"}}},
	}
	if err := w.Validate(context.Background()); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	s := NewStore(storeDir(t))
	if err := s.Create(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	w.DefaultAgent = "claude"
	if !reflect.DeepEqual(got, w) {
		t.Errorf("Get() = %+v, want %+v", got, w)
	}
}

func TestStore_Load_NameMustBeValidAndMatchTheFileStem(t *testing.T) {
	tests := []struct {
		name    string
		stem    string
		fileKey string
		wantErr bool
	}{
		{"no name key", "shop", "", false},
		{"name equals stem", "shop", "shop", false},
		{"other name", "shop", "other", true},
		{"path traversal", "shop", "../x", true},
		{"uppercase", "shop", "Shop", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := storeDir(t)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			body := "[[repos]]\npath = \"/src/api\"\n"
			if tt.fileKey != "" {
				body = fmt.Sprintf("name = %q\n", tt.fileKey) + body
			}
			file := filepath.Join(dir, tt.stem+".toml")
			if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			s := NewStore(dir)
			_, getErr := s.Get(tt.stem)
			_, listErr := s.List()
			if !tt.wantErr {
				if getErr != nil || listErr != nil {
					t.Fatalf("Get() = %v, List() = %v, want nil", getErr, listErr)
				}
				return
			}
			for where, err := range map[string]error{"Get()": getErr, "List()": listErr} {
				if err == nil || !strings.Contains(err.Error(), file) {
					t.Errorf("%s = %v, want an error naming %s", where, err, file)
				}
			}
		})
	}
}

func TestImport_ControlCharacterInFolderIsRefusedAndWritesNothing(t *testing.T) {
	tests := []struct {
		name string
		doc  func(dirWithCtl string) map[string]any
	}{
		{"folder path", func(d string) map[string]any { return map[string]any{"path": d} }},
		{"folder name", func(string) map[string]any { return map[string]any{"path": ".", "name": "a\x03b"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			folder := "re\x03po"
			ctl := gitRepo(t, filepath.Join(root, folder))
			gitRepo(t, root)
			raw, err := json.Marshal(map[string]any{"folders": []any{tt.doc(ctl)}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), `\u0003`) {
				t.Fatalf("fixture has no \\u0003 escape: %s", raw)
			}
			file := filepath.Join(root, "shop.code-workspace")
			if err := os.WriteFile(file, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			dir := storeDir(t)

			w, err := Import(file, "")
			if err == nil {
				err = NewStore(dir).Create(context.Background(), w)
			}
			if err == nil {
				t.Fatal("Import and Create = nil, want an error")
			}
			if files := listDir(t, dir); len(files) != 0 {
				t.Errorf("files written: %q", files)
			}
		})
	}
}
