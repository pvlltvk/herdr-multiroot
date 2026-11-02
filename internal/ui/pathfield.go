package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

const maxCandidates = 8

// pathField is a text input whose Tab completes file system paths the way a
// shell does: one match is taken, several are narrowed to their common
// prefix and listed under the field.
type pathField struct {
	input      textinput.Model
	candidates []string
	wantFile   func(name string) bool
}

func newPathField(placeholder string, wantFile func(name string) bool) pathField {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = placeholder
	return pathField{input: in, wantFile: wantFile}
}

func (f *pathField) Value() string { return f.input.Value() }

func (f *pathField) SetValue(s string) {
	f.input.SetValue(s)
	f.input.CursorEnd()
	f.candidates = nil
}

func (f *pathField) Focus() tea.Cmd { return f.input.Focus() }

func (f *pathField) Blur() { f.input.Blur() }

// complete runs Tab completion against base and home and reports whether
// anything matched.
func (f *pathField) complete(base, home string) bool {
	typed := f.input.Value()
	matches := completePath(typed, base, home, f.wantFile)
	switch len(matches) {
	case 0:
		f.candidates = nil
		return false
	case 1:
		f.SetValue(matches[0])
		return true
	}
	if p := commonPrefix(matches); len(p) > len(typed) {
		f.input.SetValue(p)
		f.input.CursorEnd()
	}
	f.candidates = matches
	return true
}

func (f *pathField) Update(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		f.candidates = nil
	}
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	return cmd
}

func (f *pathField) View() string {
	var b strings.Builder
	b.WriteString("  " + f.input.View())
	for i, c := range f.candidates {
		if i == maxCandidates {
			fmt.Fprintf(&b, "\n      … and %d more", len(f.candidates)-maxCandidates)
			break
		}
		b.WriteString("\n    " + c)
	}
	return b.String()
}

func commonPrefix(list []string) string {
	p := list[0]
	for _, s := range list[1:] {
		for !strings.HasPrefix(s, p) {
			_, n := utf8.DecodeLastRuneInString(p)
			p = p[:len(p)-n]
		}
	}
	return p
}
