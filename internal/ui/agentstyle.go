package ui

import "charm.land/lipgloss/v2"

// agentStyles use the 16 ANSI colours, which every terminal theme maps to
// something readable. Agents not listed here, such as custom ones, are bold.
var agentStyles = map[string]lipgloss.Style{
	"claude": lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("3")),
	"codex":  lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("2")),
	"omp":    lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("4")),
}

func agentStyle(name string) lipgloss.Style {
	if s, ok := agentStyles[name]; ok {
		return s
	}
	return lipgloss.NewStyle().Bold(true)
}
