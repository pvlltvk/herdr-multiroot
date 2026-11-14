package herdr

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want Version
	}{
		{"herdr 0.9.5\n", Version{0, 9, 5}},
		{"herdr 0.9.1", Version{0, 9, 1}},
		{"herdr 1.12.0-beta.2\n", Version{1, 12, 0}},
	} {
		r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return []byte(tc.out), nil }}
		got, err := NewWithRunner(r).Version(context.Background())
		if err != nil {
			t.Fatalf("Version(%q): %v", tc.out, err)
		}
		if got != tc.want {
			t.Errorf("Version(%q) = %v, want %v", tc.out, got, tc.want)
		}
		assertArgs(t, r, "--version")
	}
}

func TestVersion_RejectsOutputItCannotRead(t *testing.T) {
	for _, out := range []string{"", "herdr", "herdr x.y.z", "tmux 3.4", "herdr 0.9"} {
		r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return []byte(out), nil }}
		if v, err := NewWithRunner(r).Version(context.Background()); err == nil {
			t.Errorf("Version(%q) = %v, want an error", out, v)
		}
	}
}

func TestVersion_AtLeast(t *testing.T) {
	v := Version{0, 9, 2}
	for _, tc := range []struct {
		min  Version
		want bool
	}{
		{Version{0, 9, 2}, true},
		{Version{0, 9, 1}, true},
		{Version{0, 8, 9}, true},
		{Version{0, 9, 3}, false},
		{Version{0, 10, 0}, false},
		{Version{1, 0, 0}, false},
	} {
		if got := v.AtLeast(tc.min); got != tc.want {
			t.Errorf("%v.AtLeast(%v) = %v, want %v", v, tc.min, got, tc.want)
		}
	}
}

func TestReportAgent(t *testing.T) {
	r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return nil, nil }}
	err := NewWithRunner(r).ReportAgent(context.Background(), "w1:p2", AgentReport{
		Source:    "multiroot",
		Agent:     "claude",
		State:     "idle",
		Seq:       1794377938000000000,
		SessionID: "s-1",
		Resume:    []string{"env", "MULTIROOT_TASK_ID=ab12", "claude", "--resume", "s-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "pane", "report-agent", "w1:p2",
		"--source", "multiroot", "--agent", "claude", "--state", "idle",
		"--seq", "1794377938000000000", "--agent-session-id", "s-1",
		"--", "env", "MULTIROOT_TASK_ID=ab12", "claude", "--resume", "s-1")
}

func TestReportAgent_WithoutSessionOrResume(t *testing.T) {
	r := &fakeRunner{respond: func(context.Context, []string) ([]byte, error) { return nil, nil }}
	err := NewWithRunner(r).ReportAgent(context.Background(), "w1:p2", AgentReport{Source: "multiroot", Agent: "codex", State: "idle", Seq: 7})
	if err != nil {
		t.Fatal(err)
	}
	assertArgs(t, r, "pane", "report-agent", "w1:p2", "--source", "multiroot", "--agent", "codex", "--state", "idle", "--seq", "7")
}

func TestCheckResumeArgv_Accepts(t *testing.T) {
	ok := [][]string{
		{"env", "A=1", "claude", "--resume", "id"},
		{"claude"},
		{"node-22.1_x+y"},
		append([]string{"env"}, make64("a")[1:]...),
		{"env", strings.Repeat("x", maxResumeBytes-len("env")-2)},
	}
	for _, argv := range ok {
		if err := CheckResumeArgv(argv); err != nil {
			t.Errorf("CheckResumeArgv(%.60q) = %v, want nil", argv, err)
		}
	}
}

func TestCheckResumeArgv_Rejects(t *testing.T) {
	bad := map[string][]string{
		"empty":             nil,
		"empty first word":  {"", "x"},
		"path as command":   {"/usr/bin/env", "claude"},
		"relative command":  {"./claude"},
		"space in command":  {"my env"},
		"apostrophe":        {"env", "NOTE=it's", "claude"},
		"newline":           {"env", "A=1\n2", "claude"},
		"tab":               {"env", "A=\t", "claude"},
		"escape char":       {"env", "A=\x1b[0m", "claude"},
		"delete char":       {"env", "A=\x7f", "claude"},
		"65 args":           append(make64("a"), "one-more"),
		"one byte too long": {"env", strings.Repeat("x", maxResumeBytes-len("env")-1)},
	}
	for name, argv := range bad {
		err := CheckResumeArgv(argv)
		if err == nil {
			t.Errorf("%s: CheckResumeArgv(%.60q) = nil, want an error", name, argv)
			continue
		}
		if !errors.Is(err, ErrResumeArgv) {
			t.Errorf("%s: error %v is not ErrResumeArgv", name, err)
		}
	}
}

// make64 returns maxResumeArgs words, the first of them "env".
func make64(word string) []string {
	argv := make([]string, maxResumeArgs)
	argv[0] = "env"
	for i := 1; i < len(argv); i++ {
		argv[i] = word
	}
	return argv
}

func TestCheckResumeArgv_NamesWordAndKey_WithoutLeakingValue(t *testing.T) {
	tests := []struct {
		name    string
		argv    []string
		want    []string
		notWant []string
	}{
		{
			name:    "apostrophe in an env word",
			argv:    []string{"env", "API_TOKEN=ab'cd", "claude"},
			want:    []string{"word 2", "API_TOKEN"},
			notWant: []string{"ab'cd", "API_TOKEN=ab"},
		},
		{
			name:    "control character in an env word",
			argv:    []string{"env", "A=1", "SECRET=x\ny", "claude"},
			want:    []string{"word 3", "SECRET"},
			notWant: []string{"x\ny", "SECRET=x"},
		},
		{
			name:    "apostrophe in a plain word",
			argv:    []string{"claude", "--resume", "it's-secret"},
			want:    []string{"word 3"},
			notWant: []string{"it's-secret", "secret"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckResumeArgv(tt.argv)

			if !errors.Is(err, ErrResumeArgv) {
				t.Fatalf("err = %v, want ErrResumeArgv", err)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(err.Error(), w) {
					t.Errorf("error %q leaks %q", err, w)
				}
			}
		})
	}
}
