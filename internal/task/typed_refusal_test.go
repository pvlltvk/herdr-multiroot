package task

import (
	"context"
	"errors"
	"testing"
)

func TestStart_RefusesControlCharacterInMultirootPath_BeforeAnythingChanges(t *testing.T) {
	t.Run("shared", func(t *testing.T) {
		f := &fakeHerdr{handlers: startHandlers(t)}
		m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
		m.Self = "/opt/multi\x03root"
		before := loadState(t, store)

		_, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})

		if !errors.Is(err, ErrControlCharacter) {
			t.Fatalf("err = %v, want ErrControlCharacter", err)
		}
		assertNothingChangedInHerdr(t, f)
		assertStateUnchanged(t, store, before)
	})
	t.Run("isolated", func(t *testing.T) {
		r := newRollbackEnv(t, false)
		r.m.Self = "/opt/multi\x03root"

		err := r.start(context.Background())

		if !errors.Is(err, ErrControlCharacter) {
			t.Fatalf("err = %v, want ErrControlCharacter", err)
		}
		assertNothingChangedInHerdr(t, r.herdr)
		r.assertNothingLeft(t)
	})
}

func TestReopen_ClosedTask_RefusesControlCharacter_WhenHerdrWorkspaceMissing(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.f.handlers["workspace list"] = replyWith([]byte(reopenNoWorkspaces))
	e.m.Self = "/opt/multi\x03root"
	before := loadState(t, e.store)

	_, err := e.reopen(ReopenOpts{})

	if !errors.Is(err, ErrControlCharacter) {
		t.Fatalf("err = %v, want ErrControlCharacter", err)
	}
	assertNothingChangedInHerdr(t, e.f)
	assertStateUnchanged(t, e.store, before)
}
