package task

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// tokenLimit is the most characters herdr keeps of a token value.
const tokenLimit = 80

// minDetail is how short fitToken shortens a branch before it gives up on
// branches altogether.
const minDetail = 8

const tokenSep = " · "

// repoHead is what the $repos token shows for one repo. An empty branch
// means the repo could not be read.
type repoHead struct {
	name   string
	branch string
	dirty  bool
}

// repoWork is what the $task token shows for one repo of an isolated task.
// commits is -1 when the task's base no longer resolves.
type repoWork struct {
	name    string
	gone    bool
	commits int
	dirty   bool
}

func readRepoHead(ctx context.Context, r workspace.Repo) repoHead {
	head := repoHead{name: r.DirName()}
	dir, err := r.Dir()
	if err != nil {
		return head
	}
	if ok, err := gitx.IsWorkTree(ctx, dir); err != nil || !ok {
		return head
	}
	branch, err := gitx.HeadName(ctx, dir)
	if err != nil {
		return head
	}
	changes, err := gitx.StatusChanges(ctx, dir)
	if err != nil {
		return head
	}
	head.branch = branch
	head.dirty = len(changes.Tracked)+len(changes.Untracked) > 0
	return head
}

// tokenPart is one repo in a token: name, an optional detail and a marker.
type tokenPart struct {
	name, detail, mark string
	shrinkable         bool
}

func (p tokenPart) String() string {
	if p.detail == "" {
		return p.name + p.mark
	}
	return p.name + " " + p.detail + p.mark
}

func reposToken(heads []repoHead) string {
	parts := make([]tokenPart, 0, len(heads))
	for _, h := range heads {
		p := tokenPart{name: h.name, detail: h.branch, shrinkable: true}
		if h.branch == "" {
			p.detail, p.shrinkable = "?", false
		}
		if h.dirty {
			p.mark = "*"
		}
		parts = append(parts, p)
	}
	return fitToken(parts)
}

func taskToken(work []repoWork) string {
	var parts []tokenPart
	for _, w := range work {
		p := tokenPart{name: w.name}
		switch {
		case w.gone:
			p.detail = "gone"
		case w.commits < 0:
			p.detail = "+?"
		case w.commits > 0:
			p.detail = "+" + strconv.Itoa(w.commits)
		}
		if w.dirty {
			p.mark = "*"
		}
		if p.detail == "" && p.mark == "" {
			continue
		}
		parts = append(parts, p)
	}
	return fitToken(parts)
}

// fitToken joins parts within tokenLimit: it shortens the longest branch
// from the left first, then drops the details, then cuts the text.
func fitToken(parts []tokenPart) string {
	join := func() string {
		s := make([]string, len(parts))
		for i, p := range parts {
			s[i] = p.String()
		}
		return strings.Join(s, tokenSep)
	}
	for {
		over := utf8.RuneCountInString(join()) - tokenLimit
		if over <= 0 {
			return join()
		}
		longest := -1
		for i, p := range parts {
			n := utf8.RuneCountInString(p.detail)
			if p.shrinkable && n > minDetail && (longest < 0 || n > utf8.RuneCountInString(parts[longest].detail)) {
				longest = i
			}
		}
		if longest < 0 {
			break
		}
		parts[longest].detail = shortenLeft(parts[longest].detail, max(minDetail, utf8.RuneCountInString(parts[longest].detail)-over))
	}
	for i := range parts {
		parts[i].detail = ""
	}
	return cut(join(), tokenLimit)
}

// shortenLeft keeps the last n-1 characters of s behind an ellipsis.
func shortenLeft(s string, n int) string {
	r := []rune(s)
	return "…" + string(r[len(r)-(n-1):])
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
