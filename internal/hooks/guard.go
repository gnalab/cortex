// reference-transaction: dev, main and tags of the project a session works in stay as the owner left them.
package hooks

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
)

// ProjectVariable names the folder of the project's repo where the guard acts; outside a session it is unset.
const ProjectVariable = "CORTEX_PROJECT"

func guard(p *output.Printer, state string, input io.Reader) int {
	text, readErr := io.ReadAll(input)
	var refs []string
	for line := range strings.Lines(string(text)) {
		if fields := strings.Fields(line); len(fields) == 3 {
			refs = append(refs, fields[2])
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
	if !touchesBranchOrTag(refs) {
		return 0
	}
	found, err := settings.User()
	if err != nil {
		p.Error(err)
		return 1
	}
	var guarded []string
	for _, ref := range refs {
		if name, tag := strings.CutPrefix(ref, "refs/tags/"); tag {
			guarded = append(guarded, "the tag "+name)
		} else if ref == "refs/heads/"+found.Branches.Dev || ref == "refs/heads/"+found.Branches.Main {
			guarded = append(guarded, strings.TrimPrefix(ref, "refs/heads/"))
		}
	}
	if len(guarded) == 0 || !isProject(project) {
		return 0
	}
	p.Error(output.Problem(output.List(guarded, "and")+" can't be changed in this session", "commit on a branch"))
	return 1
}

func touchesBranchOrTag(refs []string) bool {
	for _, ref := range refs {
		if strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/") {
			return true
		}
	}
	return false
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
