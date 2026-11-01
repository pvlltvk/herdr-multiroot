package workspace

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImport_CommentsAndTrailingCommas(t *testing.T) {
	path := fixturePath(t, "comments.code-workspace")
	base := filepath.Dir(path)
	got, err := Import(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "comments" {
		t.Errorf("Name = %q, want comments", got.Name)
	}
	want := []Repo{
		{Path: filepath.Join(base, "api"), Name: "backend"},
		{Path: filepath.Join(base, "libs", "web")},
		{Path: "/opt/abs/repo", Name: "abs"},
	}
	if !reflect.DeepEqual(got.Repos, want) {
		t.Errorf("Repos = %+v, want %+v", got.Repos, want)
	}
}

func TestImport_RelativePathsResolveAgainstFileDir(t *testing.T) {
	path := fixturePath(t, "plain.code-workspace")
	base := filepath.Dir(path)
	got, err := Import(path, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []Repo{
		{Path: filepath.Join(base, "one")},
		{Path: filepath.Join(filepath.Dir(base), "sibling")},
	}
	if !reflect.DeepEqual(got.Repos, want) {
		t.Errorf("Repos = %+v, want %+v", got.Repos, want)
	}
	for _, r := range got.Repos {
		if !filepath.IsAbs(r.Path) {
			t.Errorf("path %q is not absolute", r.Path)
		}
	}
}

func TestImport_RelativeFilePath(t *testing.T) {
	got, err := Import(filepath.Join("testdata", "plain.code-workspace"), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got.Repos {
		if !filepath.IsAbs(r.Path) {
			t.Errorf("path %q is not absolute", r.Path)
		}
	}
}

func TestImport_Name(t *testing.T) {
	tests := []struct {
		name string
		file string
		arg  string
		want string
	}{
		{"stem", "plain.code-workspace", "", "plain"},
		{"stem slugified", "My Shop.code-workspace", "", "my-shop"},
		{"explicit name overrides stem", "My Shop.code-workspace", "storefront", "storefront"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Import(fixturePath(t, tt.file), tt.arg)
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tt.want {
				t.Errorf("Name = %q, want %q", got.Name, tt.want)
			}
		})
	}
}

func TestImport_Errors(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		wantErr string
	}{
		{"folder with only uri", "uri-only.code-workspace", "uri"},
		{"malformed json", "malformed.code-workspace", ""},
		{"missing file", "does-not-exist.code-workspace", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Import(fixturePath(t, tt.file), "")
			if err == nil {
				t.Fatal("Import() = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not mention %q", err, tt.wantErr)
			}
		})
	}
}
