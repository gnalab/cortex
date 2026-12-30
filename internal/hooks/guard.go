// reference-transaction: the default branch and tags of the project a session works in stay as the owner left them.
package hooks

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
)

// ProjectVariable names the folder of the project's repo where the guard acts; outside a session it is unset.
const ProjectVariable = "CORTEX_PROJECT"

func guard(p *output.Printer, state string, input io.Reader) int {
	text, readErr := io.ReadAll(input)
	var updates []update
	for line := range strings.Lines(string(text)) {
		if fields := strings.Fields(line); len(fields) == 3 {
			updates = append(updates, update{ref: fields[2], to: fields[1]})
		}
	}
	project := os.Getenv(ProjectVariable)
	if project == "" || state != "prepared" {
		return 0
	}
	if readErr != nil {
		p.Error(readErr)
		return 1
	}
	if !slices.ContainsFunc(updates, update.matters) {
		return 0
	}
	branch, named := git.DefaultBranchHere()
	// what stays as it is, and what may only follow the remote, since it says which branch that is and what counts there
	var guarded, followed []string
	for _, update := range updates {
		switch name, tag := strings.CutPrefix(update.ref, "refs/tags/"); {
		case tag:
			guarded = append(guarded, "the tag "+name)
		case update.ref == "refs/heads/"+branch:
			guarded = append(guarded, branch)
		case update.ref == git.RemoteHead && update.to != "ref:"+git.Tracking(branch),
			update.ref == git.Tracking(branch) && strings.HasPrefix(update.to, "ref:"):
			followed = append(followed, git.ShortName(update.ref))
		}
	}
	if len(guarded)+len(followed) == 0 || !isProject(project) {
		return 0
	}
	switch {
	case !named && slices.Contains(followed, git.ShortName(git.RemoteHead)):
		// git fetch creates origin/HEAD, which would leave main without protection
		p.Error(output.CommandProblem(git.ShortName(git.RemoteHead)+" isn't set, and can't be set in a session",
			git.Shown("remote", "set-head", git.Remote, "--auto")))
	case len(followed) > 0:
		p.Error(errors.New(output.List(followed, "and") + " can't be removed or redirected in a session"))
	}
	if len(guarded) > 0 {
		p.Error(output.Problem(output.List(guarded, "and")+" can't be changed in this session", "commit on a branch"))
	}
	return 1
}

// update is a line of what git gives the hook: a ref, and the commit it will have, or ref: and the ref it will point to.
type update struct{ ref, to string }

// matters tells whether the update can touch what is guarded.
func (u update) matters() bool {
	return strings.HasPrefix(u.ref, "refs/heads/") || strings.HasPrefix(u.ref, "refs/tags/") ||
		strings.HasPrefix(u.ref, git.Tracking(""))
}

// isProject tells whether git runs in the project's repo or one of its linked worktrees; a bare repo is neither.
func isProject(project string) bool {
	here, err := git.CommonDirHere()
	if err != nil {
		return false
	}
	guarded, err := filepath.EvalSymlinks(filepath.Join(project, ".git"))
	return err == nil && here == guarded
}
