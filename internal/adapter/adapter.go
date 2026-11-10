// Package adapter turns a task into the command that starts a coding agent.
package adapter

// Spec describes the task an agent is started for. Dirs[0] is the primary
// directory, which is also the working directory of the agent.
type Spec struct {
	TaskID string
	Dirs   []string
	Notes  string
}

// Launch is the command to run in the task's pane and the extra environment
// it needs.
type Launch struct {
	Argv []string
	Env  []string // KEY=value
}

// Adapter knows how to start one coding agent.
type Adapter interface {
	Name() string
	Start(spec Spec) (Launch, error)
}

// Builtin returns the adapters shipped with multiroot, keyed by name.
func Builtin() map[string]Adapter {
	c := Claude()
	return map[string]Adapter{c.Name(): c}
}
