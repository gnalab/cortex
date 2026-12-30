// What a repo knows of its remote without asking it.
package git

import (
	"os"
	"strings"

	"cortex/internal/process"
)

// Remote is the remote that a repo's branches are pushed to, and whose default branch counts.
const Remote = "origin"

const remotes = "refs/remotes/"

// Tracking is the remote-tracking ref of a branch.
func Tracking(branch string) string {
	return remotes + Remote + "/" + branch
}

// ShortName is a remote-tracking ref as git shows it, such as origin/main; any other revision stays as it is.
func ShortName(revision string) string {
	return strings.TrimPrefix(revision, remotes)
}

// RemoteHead is the ref that names the remote's default branch; git clone and git fetch write it.
// https://git-scm.com/docs/git-config#Documentation/git-config.txt-remotenamefollowRemoteHEAD
var RemoteHead = Tracking("HEAD")

// DefaultBranch is the remote's default branch as RemoteHead names it, and main if it names none.
func (r *Repo) DefaultBranch() string {
	branch, _ := defaultBranch(process.Command{Dir: r.Top, Env: r.env})
	return branch
}

// DefaultBranchHere is DefaultBranch in the current folder, for a hook, and whether RemoteHead names it; like
// CommonDirHere, it needs no work tree.
func DefaultBranchHere() (string, bool) {
	return defaultBranch(process.Command{Env: os.Environ()})
}

func defaultBranch(in process.Command) (string, bool) {
	target, _ := in.Output("git", "symbolic-ref", "--quiet", RemoteHead)
	if branch, found := strings.CutPrefix(strings.TrimSpace(target), Tracking("")); found {
		return branch, true
	}
	return "main", false
}
