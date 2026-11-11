package adapter

import (
	"strings"
	"testing"
	"unicode"

	"github.com/BurntSushi/toml"
)

// The legacy approvals in Codex 0.167's own test suite
// (core/tests/suite/hooks.rs:4785-4787, tag rust-v0.167.0) for its plugin's
// hooks.json entries.
func TestTrustHash_ReproducesCodexFixtures(t *testing.T) {
	const command = "python3 -I -S ${PLUGIN_ROOT}/hooks/pre_tool_use_hook.py"
	for _, tc := range []struct{ event, want string }{
		{"pre_tool_use", "sha256:c9ee1aca1b5d8c72b99df6571c87d61350b09f7f4594ae30e7250a2027e9d76b"},
		{"post_tool_use", "sha256:9eef43ad6f26b1f9b94f318a50445f8bb62c363da08152a2966b73d308bf42ba"},
	} {
		if got := trustHash(tc.event, "^Bash$", command); got != tc.want {
			t.Errorf("trustHash(%s) = %s, want %s", tc.event, got, tc.want)
		}
	}
}

// Codex hashes serde_json output, which leaves &, <, > and non-ASCII as they
// are and has no matcher key when there is no matcher.
func TestTrustHash_KeepsCharactersAsSerdeJSONDoes(t *testing.T) {
	const want = "sha256:2751635be343da3f610a51a981b0570af3e676bf95014d98823c4634a34d9915"
	if got := trustHash("session_start", "", "a && b > c <d> é"); got != want {
		t.Errorf("trustHash = %s, want %s", got, want)
	}
}

type codexHookTOML struct {
	Hooks struct {
		SessionStart []struct {
			Matcher *string `toml:"matcher"`
			Hooks   []struct {
				Type    string `toml:"type"`
				Command string `toml:"command"`
			} `toml:"hooks"`
		} `toml:"SessionStart"`
		State map[string]struct {
			TrustedHash string `toml:"trusted_hash"`
		} `toml:"state"`
	} `toml:"hooks"`
}

func TestCodexHookConfig_IsOneTrustedSessionStartHook(t *testing.T) {
	for _, command := range []string{
		"/home/u/bin/multiroot hook codex-session",
		`/opt/it's "odd"/multiroot hook codex-session`,
		"/tmp/a\\b\tc/multiroot hook codex-session",
	} {
		value := codexHookConfig(command)

		if strings.ContainsRune(value, '\'') || strings.ContainsFunc(value, unicode.IsControl) {
			t.Errorf("codexHookConfig(%q) = %q, has an apostrophe or a control character", command, value)
		}
		var got codexHookTOML
		if _, err := toml.Decode(value, &got); err != nil {
			t.Fatalf("codexHookConfig(%q) = %q is not TOML: %v", command, value, err)
		}
		groups := got.Hooks.SessionStart
		if len(groups) != 1 || groups[0].Matcher != nil || len(groups[0].Hooks) != 1 {
			t.Fatalf("SessionStart = %+v, want one group with one handler and no matcher", groups)
		}
		if h := groups[0].Hooks[0]; h.Type != "command" || h.Command != command {
			t.Errorf("handler = %+v, want type command, command %q", h, command)
		}
		const key = "/<session-flags>/config.toml:session_start:0:0"
		if len(got.Hooks.State) != 1 || got.Hooks.State[key].TrustedHash != trustHash("session_start", "", command) {
			t.Errorf("state = %+v, want only %q trusted with the hook's hash", got.Hooks.State, key)
		}
	}
}
