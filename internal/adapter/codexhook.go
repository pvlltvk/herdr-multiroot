package adapter

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// codexHookTimeout is the timeout Codex gives a hook that sets none; it is
// part of the hook's trust hash.
const codexHookTimeout = 600

// codexHookConfig is the value of one `codex -c` that adds a SessionStart
// hook running command and marks it trusted, so Codex runs it without asking
// and without a change to the user's config. It is one inline table because
// Codex splits a dotted -c key on every dot, and the trust key has dots.
// The key and hash follow Codex 0.167 (hooks/src/engine/discovery.rs); a
// Codex that changed either shows the hook for review instead.
func codexHookConfig(command string) string {
	const key = "/<session-flags>/config.toml:session_start:0:0"
	return fmt.Sprintf(`hooks={SessionStart=[{hooks=[{type="command",command=%s}]}],state={%s={trusted_hash=%s}}}`,
		tomlString(command), tomlString(key), tomlString(trustHash("session_start", "", command)))
}

// trustHash is Codex's hash of a hook's normalized identity: sha256 of its
// compact JSON with sorted keys, as serde_json writes it.
func trustHash(event, matcher, command string) string {
	identity := map[string]any{
		"event_name": event,
		"hooks": []map[string]any{{
			"type":    "command",
			"command": command,
			"timeout": codexHookTimeout,
			"async":   false,
		}},
	}
	if matcher != "" {
		identity["matcher"] = matcher
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(identity); err != nil {
		panic(err) // only strings, ints and bools
	}
	sum := sha256.Sum256(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// tomlString quotes s as a TOML basic string with apostrophes and control
// characters escaped, so the result can sit in a herdr resume argv.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\'' || r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
