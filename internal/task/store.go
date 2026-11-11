package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Store keeps State in <dir>/state.json.
type Store struct {
	dir string
}

// NewStore returns a store for dir; the directory is created on first write.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

func (s *Store) statePath() string {
	return filepath.Join(s.dir, "state.json")
}

// Load reads the current state. A missing file is an empty state.
func (s *Store) Load() (*State, error) {
	b, err := os.ReadFile(s.statePath())
	if errors.Is(err, fs.ErrNotExist) {
		return newState(), nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", s.statePath(), err)
	}
	if st.Version != StateVersion {
		return nil, fmt.Errorf("%s: %w %d", s.statePath(), ErrUnsupportedVersion, st.Version)
	}
	if st.Workspaces == nil {
		st.Workspaces = map[string]WorkspaceState{}
	}
	if st.Tasks == nil {
		st.Tasks = []Task{}
	}
	return &st, nil
}

// Update applies fn to the state under an exclusive lock and saves the
// result atomically. Nothing is written if fn returns an error.
func (s *Store) Update(fn func(*State) error) error {
	unlock, err := s.flock("state.lock")
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()

	st, err := s.Load()
	if err != nil {
		return err
	}
	if err := fn(st); err != nil {
		return err
	}
	if st.Tasks == nil {
		st.Tasks = []Task{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return s.writeAtomic(append(data, '\n'))
}

func (s *Store) writeAtomic(data []byte) error {
	tmp, err := os.CreateTemp(s.dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.statePath())
}

// Lock serializes whole lifecycle operations (open, start, finish) across
// processes. It uses its own lock file, so Update can run while it is held.
func (s *Store) Lock() (unlock func() error, err error) {
	return s.flock("ops.lock")
}

// flock takes an exclusive lock on a fresh descriptor, so two holders in the
// same process exclude each other as well.
func (s *Store) flock(name string) (func() error, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
	}
	return f.Close, nil
}

// Dir is the directory that holds the state.
func (s *Store) Dir() string { return s.dir }
