package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ContextDir is the directory the user was in when the popup opened: the
// focused pane's cwd from herdr's plugin context, else the process cwd. The
// popup itself runs in the plugin's root, so its own cwd says nothing.
func ContextDir(getenv func(string) string, getwd func() (string, error)) string {
	var ctx struct {
		FocusedPaneCwd string `json:"focused_pane_cwd"`
	}
	if raw := getenv("HERDR_PLUGIN_CONTEXT_JSON"); raw != "" {
		if json.Unmarshal([]byte(raw), &ctx) == nil && ctx.FocusedPaneCwd != "" {
			return ctx.FocusedPaneCwd
		}
	}
	dir, err := getwd()
	if err != nil {
		return ""
	}
	return dir
}

// ContextWorkspaceID returns the herdr workspace the plugin pane was opened
// from, or "" when herdr did not say.
func ContextWorkspaceID(getenv func(string) string) string {
	var ctx struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if json.Unmarshal([]byte(getenv("HERDR_PLUGIN_CONTEXT_JSON")), &ctx) != nil {
		return ""
	}
	return ctx.WorkspaceID
}

// ContextTabID returns the herdr tab the plugin pane was opened from, which
// herdr closes the pane with, or "" when herdr did not say.
func ContextTabID(getenv func(string) string) string {
	var ctx struct {
		TabID string `json:"tab_id"`
	}
	if json.Unmarshal([]byte(getenv("HERDR_PLUGIN_CONTEXT_JSON")), &ctx) != nil {
		return ""
	}
	return ctx.TabID
}

// resolvePath turns what the user typed into a clean absolute path: ~ is
// home, a relative path is relative to base.
func resolvePath(input, base, home string) string {
	switch {
	case input == "":
		return ""
	case input == "~":
		return home
	case strings.HasPrefix(input, "~/"):
		return filepath.Join(home, input[2:])
	case filepath.IsAbs(input):
		return filepath.Clean(input)
	default:
		return filepath.Join(base, input)
	}
}

var evalSymlinks = filepath.EvalSymlinks

// displayPath writes an absolute path under home as ~/…. Paths from git have
// symlinks resolved, so a home behind a symlink (/home -> /var/home) is
// matched by its resolved spelling too, resolved only when the plain one
// misses since this runs on the UI goroutine.
func displayPath(abs, home string) string {
	if home == "" {
		return abs
	}
	if p, ok := underHome(abs, home); ok {
		return p
	}
	if resolved, err := evalSymlinks(home); err == nil && resolved != home {
		if p, ok := underHome(abs, resolved); ok {
			return p
		}
	}
	return abs
}

func underHome(abs, home string) (string, bool) {
	if abs == home {
		return "~", true
	}
	if rel, ok := strings.CutPrefix(abs, home+string(filepath.Separator)); ok {
		return "~/" + rel, true
	}
	return "", false
}

// completePath lists the entries that can follow input, spelled the way the
// user started: directories end in "/", files are offered only when wantFile
// accepts their name, and dot entries only once the user typed the dot.
func completePath(input, base, home string, wantFile func(name string) bool) []string {
	if input == "~" {
		return []string{"~/"}
	}
	dirPart, prefix := "", input
	if i := strings.LastIndex(input, "/"); i >= 0 {
		dirPart, prefix = input[:i+1], input[i+1:]
	}
	dir := base
	if dirPart != "" {
		dir = resolvePath(dirPart, base, home)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, prefix) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".")) {
			continue
		}
		if isDir(dir, e) {
			out = append(out, dirPart+name+"/")
		} else if wantFile != nil && wantFile(name) {
			out = append(out, dirPart+name)
		}
	}
	sort.Strings(out)
	return out
}

func isDir(dir string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, e.Name()))
	return err == nil && fi.IsDir()
}
