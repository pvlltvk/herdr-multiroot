package ui

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
)

var ansiSeq = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansiSeq.ReplaceAllString(s, "") }

func TestAgentStyleDistinguishesKnownAgents(t *testing.T) {
	seen := map[string]string{}
	for _, name := range []string{"claude", "codex", "omp"} {
		out := agentStyle(name).Render(name)
		if !strings.Contains(out, "\x1b[") {
			t.Errorf("%s renders without ANSI: %q", name, out)
		}
		rest := strings.Replace(out, name, "", 1)
		if other, ok := seen[rest]; ok {
			t.Errorf("%s and %s share a style: %q", name, other, rest)
		}
		seen[rest] = name
	}
}

func TestAgentStyleFallsBackToBold(t *testing.T) {
	for _, name := range []string{"aider", ""} {
		s := agentStyle(name)
		if !s.GetBold() {
			t.Errorf("agentStyle(%q) is not bold", name)
		}
		if s.GetForeground() != (lipgloss.NoColor{}) {
			t.Errorf("agentStyle(%q) has a colour, want none", name)
		}
	}
}

func TestStyledRowKeepsTextAndWidth(t *testing.T) {
	plain := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)
	colored := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)
	colored.color = true

	for i := range plain.rows {
		p, c := plain.rowLine(i), colored.rowLine(i)
		if stripANSI(c) != p {
			t.Errorf("row %d: stripped %q, want %q", i, stripANSI(c), p)
		}
		if utf8.RuneCountInString(stripANSI(c)) != utf8.RuneCountInString(p) {
			t.Errorf("row %d changed width", i)
		}
	}
	if got := colored.rowLine(2); !strings.Contains(got, "\x1b[") {
		t.Errorf("claude row has no ANSI with colour on: %q", got)
	}
	if got := plain.rowLine(2); strings.Contains(got, "\x1b[") {
		t.Errorf("row has ANSI with colour off: %q", got)
	}
}

func TestStyledRowTruncatedInsideAgentStaysPlain(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 40, 24)
	m.color = true
	m.width = 30
	got := m.rowLine(2)
	if utf8.RuneCountInString(stripANSI(got)) > m.treeWidth() {
		t.Errorf("row %q is wider than %d", stripANSI(got), m.treeWidth())
	}
}

func TestStyledDetailsHeading(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 100, 24)
	m.cursor = 2
	plain := m.detailLines(60, 10)
	m.color = true
	colored := m.detailLines(60, 10)
	if stripANSI(colored[0]) != plain[0] || !strings.Contains(colored[0], "\x1b[") {
		t.Errorf("heading = %q, want %q with ANSI", colored[0], plain[0])
	}
}
