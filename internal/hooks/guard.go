// reference-transaction: a session can't change the default branch and the tags of its project.
package hooks

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
)

// the folder of the project's repo; unset outside a session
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
	if !slices.ContainsFunc(updates, update.mayTouchGuarded) {
		return 0
	}
	branch, named := git.DefaultBranchHere()
	// followed may only follow the remote, since it says which branch is the default one and what counts there
	var guarded, followed []string
	for _, update := range updates {
		switch name, tag := strings.CutPrefix(update.ref, "refs/tags/"); {
		case tag:
			guarded = append(guarded, "the tag "+name)
		case update.ref == "refs/heads/"+branch:
			guarded = append(guarded, branch)
		case update.ref == git.RemoteHead && update.to != "ref:"+git.TrackingRef(branch),
			update.ref == git.TrackingRef(branch) && strings.HasPrefix(update.to, "ref:"):
			followed = append(followed, git.ShortName(update.ref))
		}
	}
	if len(guarded)+len(followed) == 0 {
		return 0
	}
	inProject, err := runsInProject(project)
	if err != nil {
		p.Error(fmt.Errorf("can't tell whether this is the repo of %s: %w", ProjectVariable, err))
		return 1
	}
	if !inProject {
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

// to is a commit, or ref: and the ref it will point to
type update struct{ ref, to string }

func (u update) mayTouchGuarded() bool {
	return strings.HasPrefix(u.ref, "refs/heads/") || strings.HasPrefix(u.ref, "refs/tags/") ||
		strings.HasPrefix(u.ref, git.TrackingRef(""))
}

func runsInProject(project string) (bool, error) {
	here, err := git.CommonDirHere()
	if err != nil {
		return false, err
	}
	guarded, err := git.CommonDirOf(project)
	return here == guarded, err
}
