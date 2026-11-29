package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStore_List_RefusesAFileStemThatIsNotAValidName_WhenTheFileHasNoNameKey(t *testing.T) {
	for _, stem := range []string{"Foo Bar", "x\x1b", "UPPER", "-lead", "a.b"} {
		t.Run(fmt.Sprintf("%q", stem), func(t *testing.T) {
			dir := storeDir(t)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, stem+".toml")
			if err := os.WriteFile(file, []byte("[[repos]]\npath = \"/src/api\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := NewStore(dir).List()
			if err == nil {
				t.Fatalf("List() = nil, want an error naming %q", file)
			}
			if !strings.Contains(err.Error(), file) && !strings.Contains(err.Error(), fmt.Sprintf("%q", file)[1:len(fmt.Sprintf("%q", file))-1]) {
				t.Errorf("List() = %q, want it to name the file %q", err, file)
			}
		})
	}
}

func TestStore_List_StopsAtTheFirstBadFileName(t *testing.T) {
	dir := storeDir(t)
	good := Workspace{Name: "aaa", Repos: []Repo{{Path: "/src/api"}}}
	writeWorkspaceFile(t, dir, "aaa", good)
	bad := filepath.Join(dir, "Foo Bar.toml")
	if err := os.WriteFile(bad, []byte("[[repos]]\npath = \"/src/api\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := NewStore(dir).List()
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("List() = %v, %v; want an error naming %s", list, err, bad)
	}
}

func TestValidate_AcceptsDefaultAgentsAndAbsoluteNotes(t *testing.T) {
	api := newRepo(t, "api")
	for _, agent := range []string{"", "claude", "codex", "my-agent", "My Agent 2"} {
		for _, notes := range []string{"", "~/notes.md", "/abs/notes.md"} {
			t.Run(fmt.Sprintf("agent %q notes %q", agent, notes), func(t *testing.T) {
				w := Workspace{Name: "shop", DefaultAgent: agent, Notes: notes, Repos: []Repo{{Path: api}}}
				if err := w.Validate(context.Background()); err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				dir := storeDir(t)
				writeWorkspaceFile(t, dir, "shop", w)
				if _, err := NewStore(dir).Get("shop"); err != nil {
					t.Errorf("Get() = %v, want nil", err)
				}
			})
		}
	}
}
