// Package adapter turns a task into the command that starts a coding agent.
package adapter

// Spec describes the task an agent is started for. Dirs[0] is the primary
// directory, which is also the working directory of the agent.
type Spec struct {
	TaskID string
	Dirs   []string
	// Notes is the notes file and NotesText its content, for agents that
	// take the text rather than a path.
	Notes     string
	NotesText string
	// Self is the multiroot binary and StateDir its state directory. With
	// both set, an adapter that can resume adds a hook that reports the
	// agent's session to multiroot.
	Self     string
	StateDir string
}

// Launch is the command to run in the task's pane, the extra environment
// it needs, files that must exist before it runs, and warnings for the
// user about what this launch lacks. SessionID is the agent session the
// launcher chose for a new conversation, for agents that take the id on the
// command line; "" when the agent picks its own.
type Launch struct {
	Argv      []string
	SessionID string
	Env       []string          // KEY=value
	Files     map[string][]byte // absolute path to content
	Warnings  []string
}

// Adapter knows how to start one coding agent.
type Adapter interface {
	Name() string
	Start(spec Spec) (Launch, error)
	// Resume returns the command that continues the agent's session
	// sessionID, or false when the adapter cannot resume it.
	Resume(sessionID string, spec Spec) (Launch, bool)
}

// ResumeExplainer is implemented by adapters that can say why Resume fails.
type ResumeExplainer interface {
	// NoResumeReason returns why Resume(sessionID, spec) reports false, or ""
	// when it would succeed.
	NoResumeReason(sessionID string, spec Spec) string
}

// Builtin returns the adapters shipped with multiroot, keyed by name.
func Builtin() map[string]Adapter {
	return map[string]Adapter{"claude": Claude(), "codex": builtinCodex, "omp": builtinOmp}
}

// builtinCodex is shared so `codex --version` runs at most once per process.
var builtinCodex = NewCodex(codexVersion, codexUserInstructions)

// builtinOmp is shared so `omp --version` runs at most once per process.
var builtinOmp = NewOmp(ompVersion, newOmpID)
