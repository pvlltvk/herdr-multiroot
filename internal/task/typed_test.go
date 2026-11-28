package task

import (
	"context"
	"errors"
	"testing"
)

func TestTypeInPane_RefusesControlCharacter(t *testing.T) {
	tests := []struct{ name, c string }{
		{"ctrl-c", "\x03"},
		{"carriage return", "\r"},
		{"newline", "\n"},
		{"escape", "\x1b"},
		{"delete", "\x7f"},
		{"next line", "\u0085"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeHerdr{handlers: startHandlers(t)}
			m, _ := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

			err := m.typeInPane(context.Background(), "w1:p2", "echo pre"+tt.c+"post")

			if !errors.Is(err, ErrControlCharacter) {
				t.Fatalf("err = %v, want ErrControlCharacter", err)
			}
			f.assertCalls(t)
		})
	}
}

func TestTypeInPane_RunsPlainText_WithoutControlCharacter(t *testing.T) {
	text := `cd '/src/it'\''s' && "$HOME"/bin/run --name=héllo ünï  日本語`
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, _ := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

	if err := m.typeInPane(context.Background(), "w1:p2", text); err != nil {
		t.Fatal(err)
	}

	f.assertCalls(t, []string{"pane", "run", "w1:p2", text})
}
