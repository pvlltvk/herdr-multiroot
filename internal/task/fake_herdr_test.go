package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

type herdrHandler func(args []string) ([]byte, error)

type fakeHerdr struct {
	calls    [][]string
	handlers map[string]herdrHandler
}

// Run refuses to run once ctx is done, as exec.CommandContext does.
func (f *fakeHerdr) Run(ctx context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("fake herdr: unexpected args %q", args)
	}
	h, ok := f.handlers[strings.Join(args[:min(2, len(args))], " ")]
	if !ok {
		return nil, fmt.Errorf("fake herdr: unexpected command %q", args)
	}
	return h(args)
}

func (f *fakeHerdr) client() *herdr.Client { return herdr.NewWithRunner(f) }

func (f *fakeHerdr) assertCalls(t *testing.T, want ...[]string) {
	t.Helper()
	if len(f.calls) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("herdr calls = %q, want %q", f.calls, want)
	}
}

func herdrFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "herdr", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func replyWith(out []byte) herdrHandler {
	return func([]string) ([]byte, error) { return out, nil }
}

func failWith(stderr []byte) herdrHandler {
	return func([]string) ([]byte, error) {
		return nil, &herdr.ExitError{Stderr: stderr, Err: errors.New("exit status 1")}
	}
}
