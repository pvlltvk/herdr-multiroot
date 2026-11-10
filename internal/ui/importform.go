package ui

import (
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

type importFormOptions struct {
	Dir    string
	Home   string
	Taken  []string
	Agents []string
	Create CreateFunc
}

// importForm picks a .code-workspace file, then hands over to a workspace
// form pre-filled from it.
type importForm struct {
	opts    importFormOptions
	path    pathField
	form    *wsForm
	message string
}

func isCodeWorkspaceFile(name string) bool { return strings.HasSuffix(name, ".code-workspace") }

func newImportForm(o importFormOptions) *importForm {
	m := &importForm{opts: o, path: newPathField("path to a .code-workspace file", isCodeWorkspaceFile)}
	if o.Dir != "" {
		start := displayPath(o.Dir, o.Home)
		if !strings.HasSuffix(start, "/") {
			start += "/"
		}
		m.path.SetValue(start)
	}
	m.path.Focus()
	return m
}

func (m *importForm) busy() bool { return m.form != nil && m.form.busy() }

func (m *importForm) Update(msg tea.Msg) tea.Cmd {
	if m.form != nil {
		return m.form.Update(msg)
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m.path.Update(msg)
	}
	switch k.String() {
	case "esc":
		return func() tea.Msg { return formBackMsg{} }
	case "tab":
		if !m.path.complete(m.opts.Dir, m.opts.Home) {
			m.message = "no matching paths"
		}
		return nil
	case "enter":
		m.open()
		return nil
	}
	m.message = ""
	return m.path.Update(msg)
}

func (m *importForm) open() {
	file := resolvePath(strings.TrimSpace(m.path.Value()), m.opts.Dir, m.opts.Home)
	w, err := workspace.Import(file, "")
	if err != nil {
		m.message = err.Error()
		return
	}
	m.form = newWorkspaceForm(wsFormOptions{
		Title:  "import " + filepath.Base(file),
		Dir:    m.opts.Dir,
		Home:   m.opts.Home,
		Taken:  m.opts.Taken,
		Agents: m.opts.Agents,
		Create: m.opts.Create,
		Import: &w,
	})
}

func (m *importForm) View() string {
	if m.form != nil {
		return m.form.View()
	}
	var b strings.Builder
	b.WriteString("multiroot · import .code-workspace\n\nFile  (tab completes)\n")
	b.WriteString(m.path.View())
	if m.message != "" {
		b.WriteString("\n\n" + m.message)
	}
	b.WriteString("\n\nenter import · esc back")
	return b.String()
}

func (m *importForm) Init() tea.Cmd { return m.path.Focus() }
