package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

var (
	ErrNotFound = errors.New("workspace not found")
	ErrExists   = errors.New("workspace already exists")
)

// Store keeps one <name>.toml file per workspace in a directory.
type Store struct {
	dir string
}

// NewStore returns a store for dir; the directory is created on first write.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

func (s *Store) path(name string) string {
	return filepath.Join(s.dir, name+".toml")
}

// List returns all workspaces sorted by name.
func (s *Store) List() ([]Workspace, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Workspace
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".toml")
		if !ok || e.IsDir() {
			continue
		}
		w, err := s.load(name)
		if err != nil {
			return nil, err
		}
		list = append(list, w)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// Get loads one workspace.
func (s *Store) Get(name string) (Workspace, error) {
	if err := ValidName(name); err != nil {
		return Workspace{}, err
	}
	return s.load(name)
}

func (s *Store) load(name string) (Workspace, error) {
	if err := ValidName(name); err != nil {
		return Workspace{}, fmt.Errorf("%q: file name: %w", s.path(name), err)
	}
	var w Workspace
	if _, err := toml.DecodeFile(s.path(name), &w); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Workspace{}, fmt.Errorf("%w: %s", ErrNotFound, name)
		}
		return Workspace{}, fmt.Errorf("%s: %w", s.path(name), err)
	}
	if w.Name == "" {
		w.Name = name
	} else if err := ValidName(w.Name); err != nil {
		return Workspace{}, fmt.Errorf("%s: %w", s.path(name), err)
	}
	if w.Name != name {
		return Workspace{}, fmt.Errorf("%s: name %q must be the file name without .toml (%q)", s.path(name), w.Name, name)
	}
	if len(w.Repos) == 0 {
		return Workspace{}, fmt.Errorf("%s: no repos", s.path(name))
	}
	if err := w.checkSyntax(); err != nil {
		return Workspace{}, fmt.Errorf("%s: %w", s.path(name), err)
	}
	return w, nil
}

// Create validates w and writes it as a new workspace.
func (s *Store) Create(ctx context.Context, w Workspace) error {
	if w.DefaultAgent == "" {
		w.DefaultAgent = "claude"
	}
	if err := w.Validate(ctx); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(w); err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path(w.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrExists, w.Name)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return err
	}
	return f.Close()
}

// Update validates w and writes it over the workspace oldName, renaming its
// file when w has another name. The file is replaced in one step, so a
// failed write leaves the old one.
func (s *Store) Update(ctx context.Context, oldName string, w Workspace) error {
	if err := ValidName(oldName); err != nil {
		return err
	}
	if _, err := os.Stat(s.path(oldName)); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, oldName)
	} else if err != nil {
		return err
	}
	if w.DefaultAgent == "" {
		w.DefaultAgent = "claude"
	}
	if err := w.Validate(ctx); err != nil {
		return err
	}
	return s.replace(oldName, w)
}

// Restore writes w back over the workspace current without validating it,
// for undoing an Update: the original may name a repo that is gone by now.
func (s *Store) Restore(current string, w Workspace) error {
	if err := ValidName(current); err != nil {
		return err
	}
	if err := ValidName(w.Name); err != nil {
		return err
	}
	return s.replace(current, w)
}

func (s *Store) replace(oldName string, w Workspace) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(w); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "."+w.Name+"-*.toml")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if w.Name == oldName {
		return os.Rename(tmp.Name(), s.path(w.Name))
	}
	// A link, unlike a rename, fails when the new name was taken meanwhile.
	if err := os.Link(tmp.Name(), s.path(w.Name)); errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrExists, w.Name)
	} else if err != nil {
		return err
	}
	return os.Remove(s.path(oldName))
}

// Remove deletes a workspace's file.
func (s *Store) Remove(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	err := os.Remove(s.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return err
}
