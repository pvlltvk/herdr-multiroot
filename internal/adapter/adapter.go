// Package adapter turns a task into the command that starts a coding agent.
package adapter

// Spec describes the task an agent is started for. Dirs[0] is the primary
// directory, which is also the working directory of the agent.
type Spec struct {
	TaskID string
	Dirs   []string
	Notes  string
	// Self is the multiroot binary and StateDir its state directory. With
	// both set, an adapter that can resume adds a hook that reports the
	// agent's session to multiroot.
	Self     string
	StateDir string
}

// Launch is the command to run in the task's pane, the extra environment
// it needs, and files that must exist before it runs.
type Launch struct {
	Argv  []string
	Env   []string          // KEY=value
	Files map[string][]byte // absolute path to content
}

// Adapter knows how to start one coding agent.
type Adapter interface {
	Name() string
	Start(spec Spec) (Launch, error)
	// Resume returns the command that continues the agent's session
	// sessionID, or false when the adapter cannot resume it.
	Resume(sessionID string, spec Spec) (Launch, bool)
}

// Builtin returns the adapters shipped with multiroot, keyed by name.
func Builtin() map[string]Adapter {
	c := Claude()
	return map[string]Adapter{c.Name(): c}
}
