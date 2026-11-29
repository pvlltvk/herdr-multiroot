package adapter

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestShellJoin(t *testing.T) {
	tests := []struct {
		name string
		argv []string
		want string
	}{
		{"plain words unchanged", []string{"claude", "--add-dir", "/w/a_b-c.d", "K=v", "a@b%c+d:e,f"}, "claude --add-dir /w/a_b-c.d K=v a@b%c+d:e,f"},
		{"space", []string{"my repo"}, `'my repo'`},
		{"single quote", []string{"it's"}, `'it'"'"'s'`},
		{"double quote", []string{`say "hi"`}, `'say "hi"'`},
		{"double quote only", []string{`"`}, `'"'`},
		{"dollar and backtick", []string{"$HOME", "`id`", "$(id)"}, "'$HOME' '`id`' '$(id)'"},
		{"glob characters", []string{"*", "a?b", "[x]"}, "'*' 'a?b' '[x]'"},
		{"leading tilde", []string{"~", "~/x"}, "'~' '~/x'"},
		{"history bang", []string{"a!b"}, "'a!b'"},
		{"empty string", []string{""}, "''"},
		{"empty string among words", []string{"a", "", "b"}, "a '' b"},
		{"newline", []string{"a\nb"}, "'a\nb'"},
		{"unicode", []string{"héllo", "日本"}, "'héllo' '日本'"},
		{"empty argv", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShellJoin(tt.argv); got != tt.want {
				t.Fatalf("ShellJoin(%q) = %q, want %q", tt.argv, got, tt.want)
			}
		})
	}
}

func TestShellJoin_RoundTripsThroughShell(t *testing.T) {
	argvs := [][]string{
		{"claude", "--add-dir", "/w/a"},
		{"my repo", "other  repo"},
		{"it's", `"`, `a"b'c`, "'", "''"},
		{"$HOME", "`id`", "$(id)", `\`, `\n`, `a\'b`},
		{"*", "?", "[a-z]*", "{a,b}", "~", "~/x", "a!b", "!!"},
		{"", "a", ""},
		{"line1\nline2", "tab\there", "trail\n"},
		{"héllo", "日本語", "emoji 🚀"},
		{"a;b", "a&b", "a|b", "a>b", "a<b", "(a)", "#c", "a#b", "&&"},
		{"--flag=va lue", "-n", "-e", "%s"},
	}
	shells := []struct {
		name string
		path string
		args []string
	}{
		{"sh", "/bin/sh", []string{"-c"}},
		{"zsh", "zsh", []string{"-f", "-c"}},
	}
	for _, sh := range shells {
		t.Run(sh.name, func(t *testing.T) {
			path, err := exec.LookPath(sh.path)
			if err != nil {
				t.Skipf("%s not available: %v", sh.name, err)
			}
			for _, argv := range argvs {
				cmd := exec.Command(path, append(append([]string{}, sh.args...), "printf '%s\\0' "+ShellJoin(argv))...)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("argv %q joined as %q: %v", argv, ShellJoin(argv), err)
				}
				got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
				if !reflect.DeepEqual(got, argv) {
					t.Fatalf("round trip of %q via %q = %q", argv, ShellJoin(argv), got)
				}
			}
		})
	}
}

func TestShellJoin_HostileWordsRoundTripInEveryShell(t *testing.T) {
	words := []string{
		`a\'; echo INJECTED; #`,
		`a\\; echo INJECTED; #`,
		"it's \\ $HOME \"q\" \\n $(id) `id` * ~ !x",
		"",
		"-n",
		"--flag=-x",
		"héllo 日本語",
		"/tmp/my repo/it's here",
	}
	shells := []struct {
		name string
		args []string
	}{
		{"sh", []string{"-c"}},
		{"bash", []string{"-c"}},
		{"zsh", []string{"-f", "-c"}},
		{"fish", []string{"--no-config", "-c"}},
	}
	for _, sh := range shells {
		t.Run(sh.name, func(t *testing.T) {
			path, err := exec.LookPath(sh.name)
			if err != nil {
				t.Skipf("%s not available: %v", sh.name, err)
			}
			line := ShellJoin(words)
			out, err := exec.Command(path, append(append([]string{}, sh.args...), "printf '%s\\0' "+line)...).CombinedOutput()
			if err != nil {
				t.Fatalf("%s running %q: %v\n%s", sh.name, line, err, out)
			}
			got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
			if !reflect.DeepEqual(got, words) {
				t.Fatalf("%s read %q back as %q, want %q", sh.name, line, got, words)
			}
		})
	}
}
