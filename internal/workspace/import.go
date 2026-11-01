package workspace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tailscale/hujson"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Import reads the folders of a VS Code .code-workspace file. Relative paths
// are resolved against the file's directory. An empty name is derived from
// the file name. The result is not validated.
func Import(path, name string) (Workspace, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Workspace{}, err
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return Workspace{}, err
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		return Workspace{}, fmt.Errorf("%s: %w", path, err)
	}
	var doc struct {
		Folders []struct {
			Path string `json:"path"`
			Name string `json:"name"`
			URI  string `json:"uri"`
		} `json:"folders"`
	}
	if err := json.Unmarshal(std, &doc); err != nil {
		return Workspace{}, fmt.Errorf("%s: %w", path, err)
	}
	if len(doc.Folders) == 0 {
		return Workspace{}, fmt.Errorf("%s: no folders", path)
	}

	if name == "" {
		stem := strings.TrimSuffix(filepath.Base(abs), ".code-workspace")
		name = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(stem), "-"), "-")
	}
	w := Workspace{Name: name}
	for i, f := range doc.Folders {
		if f.Path == "" {
			return Workspace{}, fmt.Errorf("%s: folder %d has no path (uri folders are not supported)", path, i+1)
		}
		p := f.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(filepath.Dir(abs), p)
		}
		w.Repos = append(w.Repos, Repo{Path: filepath.Clean(p), Name: f.Name})
	}
	return w, nil
}
