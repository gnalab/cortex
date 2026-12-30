// What a repo knows of its remote without asking it.
package git

import (
	"os"
	"strings"

	"cortex/internal/process"
)

const Remote = "origin"

const remotes = "refs/remotes/"

func TrackingRef(branch string) string {
	return remotes + Remote + "/" + branch
}

func ShortName(revision string) string {
	return strings.TrimPrefix(revision, remotes)
}

// git clone and git fetch write it:
// https://git-scm.com/docs/git-config#Documentation/git-config.txt-remotenamefollowRemoteHEAD
var RemoteHead = TrackingRef("HEAD")

func (r *Repo) DefaultBranch() string {
	branch, _ := defaultBranch(process.Command{Dir: r.Top, Env: r.env})
	return branch
}

// like CommonDirHere, it needs no work tree
func DefaultBranchHere() (string, bool) {
	return defaultBranch(process.Command{Env: os.Environ()})
}

// false if origin/HEAD names none, and main is only assumed
func defaultBranch(in process.Command) (string, bool) {
	target, _ := in.Output("git", "symbolic-ref", "--quiet", RemoteHead)
	if branch, found := strings.CutPrefix(strings.TrimSpace(target), TrackingRef("")); found {
		return branch, true
	}
	return "main", false
}
