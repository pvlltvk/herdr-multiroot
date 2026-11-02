// Package workspace models a named group of git repositories.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
)

// Repo is one repository of a workspace.
type Repo struct {
	Path  string   `toml:"path"`
	Name  string   `toml:"name,omitempty"`
	Copy  []string `toml:"copy,omitempty"`
	Setup []string `toml:"setup,omitempty"`
}

// Workspace is a named group of repos; the first repo is primary.
type Workspace struct {
	Name         string            `toml:"name"`
	DefaultAgent string            `toml:"default_agent,omitempty"`
	Isolate      bool              `toml:"isolate"`
	Notes        string            `toml:"notes,omitempty"`
	Env          map[string]string `toml:"env,omitempty"`
	Repos        []Repo            `toml:"repos"`
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	nonSlug     = regexp.MustCompile(`[^a-z0-9]+`)
)

// ValidName checks a workspace or task name.
func ValidName(name string) error {
	if len(name) > 64 || !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name %q: use up to 64 lowercase letters, digits and dashes, starting with a letter or digit", name)
	}
	return nil
}

// ExpandPath expands a leading "~" to the home directory.
func ExpandPath(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, p[1:]), nil
}

// Dir is the repo's path with "~" expanded.
func (r Repo) Dir() (string, error) {
	return ExpandPath(r.Path)
}

// DirName is the repo's folder name inside a task's worktree directory.
func (r Repo) DirName() string {
	if r.Name != "" {
		return r.Name
	}
	dir, err := r.Dir()
	if err != nil {
		dir = r.Path
	}
	return filepath.Base(dir)
}

// Primary is the repo the agent starts in.
func (w Workspace) Primary() Repo {
	return w.Repos[0]
}

// Validate checks the name and that every repo is an existing git work tree
// with a unique folder name.
func (w Workspace) Validate(ctx context.Context) error {
	if err := ValidName(w.Name); err != nil {
		return fmt.Errorf("workspace: %w", err)
	}
	if len(w.Repos) == 0 {
		return fmt.Errorf("workspace %q has no repos", w.Name)
	}
	if err := w.checkSyntax(); err != nil {
		return err
	}
	for _, r := range w.Repos {
		if err := checkRepoDir(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// CheckRepo checks one repo on its own: an absolute or ~ path, a usable repo
// name, and an existing git work tree. Name clashes with other repos are
// checked by Validate.
func CheckRepo(ctx context.Context, r Repo) error {
	if err := checkRepoSyntax(r); err != nil {
		return err
	}
	return checkRepoDir(ctx, r)
}

// checkSyntax checks the repos without touching the filesystem: paths,
// names, copy entries, and that no two repos share a name.
func (w Workspace) checkSyntax() error {
	seen := map[string]string{}
	for _, r := range w.Repos {
		if err := checkRepoSyntax(r); err != nil {
			return err
		}
		name := r.DirName()
		if prev, ok := seen[name]; ok {
			return fmt.Errorf("repo name %q is used by both %s and %s; set a different name for one of them", name, prev, r.Path)
		}
		seen[name] = r.Path
	}
	return nil
}

func checkRepoSyntax(r Repo) error {
	if !filepath.IsAbs(r.Path) && r.Path != "~" && !strings.HasPrefix(r.Path, "~/") {
		return fmt.Errorf("repo path %q must be absolute or start with ~/", r.Path)
	}
	name := r.DirName()
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return fmt.Errorf("invalid repo name %q for %s", name, r.Path)
	}
	for _, c := range r.Copy {
		if reason := badCopyEntry(c); reason != "" {
			return fmt.Errorf("repo %s: copy entry %q %s", r.Path, c, reason)
		}
	}
	return nil
}

// badCopyEntry says why a copy entry cannot be copied from the repo into its
// worktree, or returns "".
func badCopyEntry(c string) string {
	clean := filepath.Clean(c)
	switch {
	case c == "":
		return "is empty"
	case filepath.IsAbs(c):
		return "must be relative to the repo"
	case clean == ".":
		return "must name a file or directory inside the repo"
	case clean == ".." || strings.HasPrefix(clean, "../"):
		return "points outside the repo"
	}
	return ""
}

func checkRepoDir(ctx context.Context, r Repo) error {
	dir, err := r.Dir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("repo path %s does not exist", dir)
		}
		return err
	}
	ok, err := gitx.IsWorkTree(ctx, dir)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("repo path %s is not a git repository", dir)
	}
	return nil
}

// Slug turns s into a workspace name: lower case, runs of other characters
// replaced by "-", no leading or trailing "-".
func Slug(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}
