package herdr

// Workspace is a herdr workspace as reported by the herdr CLI.
type Workspace struct {
	ID          string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	Focused     bool   `json:"focused"`
	AgentStatus string `json:"agent_status"`
	ActiveTabID string `json:"active_tab_id"`
	TabCount    int    `json:"tab_count"`
	PaneCount   int    `json:"pane_count"`
}

// Tab is a tab inside a herdr workspace.
type Tab struct {
	ID          string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	Focused     bool   `json:"focused"`
	AgentStatus string `json:"agent_status"`
	PaneCount   int    `json:"pane_count"`
}

// Pane is a terminal pane. Agent is empty when herdr detects no agent in it.
type Pane struct {
	ID            string `json:"pane_id"`
	TabID         string `json:"tab_id"`
	WorkspaceID   string `json:"workspace_id"`
	Agent         string `json:"agent"`
	AgentStatus   string `json:"agent_status"`
	Cwd           string `json:"cwd"`
	ForegroundCwd string `json:"foreground_cwd"`
	Focused       bool   `json:"focused"`
}

// Agent is an entry of `herdr agent list`.
type Agent struct {
	Agent       string `json:"agent"`
	AgentStatus string `json:"agent_status"`
	PaneID      string `json:"pane_id"`
	TabID       string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
	Cwd         string `json:"cwd"`
}

// CreateOpts are the options shared by `workspace create` and `tab create`.
type CreateOpts struct {
	Cwd   string
	Label string
	Env   []string
	Focus bool
}

// CreatedWorkspace is the result of `workspace create`.
type CreatedWorkspace struct {
	Workspace Workspace `json:"workspace"`
	Tab       Tab       `json:"tab"`
	RootPane  Pane      `json:"root_pane"`
}

// CreatedTab is the result of `tab create`.
type CreatedTab struct {
	Tab      Tab  `json:"tab"`
	RootPane Pane `json:"root_pane"`
}
