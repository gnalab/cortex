// Test of reference-transaction: dev, main and tags refused in the project, everything else passed.
package hooks_test

import (
	"path/filepath"
	"testing"

	"cortex/internal/gittest"
	"cortex/internal/hooks"
)

func TestReferenceTransaction(t *testing.T) {
	cases := []struct {
		name string
		// in is where git runs: the project, its linked worktree, its git directory, or another repo; guarded sets the variable.
		in      string
		guarded bool
		command [][]string
		refused bool
		output  string
	}{
		{name: "a commit on dev", in: "project", guarded: true, command: [][]string{{"switch", "--quiet", "dev"}, {"commit", "--allow-empty", "-m", "feat: x"}}, refused: true, output: "error: dev can't be changed in this session\n"},
		{name: "a commit on main", in: "project", guarded: true, command: [][]string{{"switch", "--quiet", "main"}, {"commit", "--allow-empty", "-m", "feat: x"}}, refused: true},
		{name: "a tag", in: "project", guarded: true, command: [][]string{{"tag", "v0.1.0"}}, refused: true},
		{name: "an annotated tag", in: "project", guarded: true, command: [][]string{{"tag", "-a", "-m", "v0.1.0", "v0.1.0"}}, refused: true},
		{name: "main moved", in: "project", guarded: true, command: [][]string{{"branch", "--force", "main", "work"}}, refused: true},
		{name: "dev reset", in: "project", guarded: true, command: [][]string{{"switch", "--quiet", "dev"}, {"reset", "--hard", "work"}}, refused: true},
		{name: "a commit on dev from a linked worktree", in: "worktree", guarded: true, command: [][]string{{"commit", "--allow-empty", "-m", "feat: x"}}, refused: true},
		{name: "dev moved from inside the git directory", in: "git directory", guarded: true, command: [][]string{{"update-ref", "refs/heads/dev", "work"}}, refused: true},
		{name: "a commit on another branch", in: "project", guarded: true, command: [][]string{{"commit", "--allow-empty", "-m", "feat: x"}}},
		{name: "a merge and a reset on another branch", in: "project", guarded: true, command: [][]string{
			{"merge", "--quiet", "--no-ff", "-m", "Merge branch 'dev'", "dev"}, {"reset", "--quiet", "--hard", "HEAD~1"},
		}},
		{name: "without the variable", in: "project", command: [][]string{{"switch", "--quiet", "dev"}, {"commit", "--allow-empty", "-m", "feat: x"}}},
		{name: "another repo", in: "other", guarded: true, command: [][]string{{"switch", "--quiet", "-c", "dev"}, {"commit", "--allow-empty", "-m", "feat: x"}}},
		{name: "a clone", in: "elsewhere", guarded: true, command: [][]string{{"clone", "--quiet", "--branch", "main", "<project>", "clone"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			project := setup(t, "")
			project.Git("branch", "dev")
			project.Git("switch", "--quiet", "-c", "work")
			project.Commit("feat: work", nil)
			folder := project.Top
			switch c.in {
			case "worktree":
				folder = filepath.Join(t.TempDir(), "on-dev")
				project.Git("worktree", "add", "--quiet", folder, "dev")
			case "git directory":
				folder = filepath.Join(project.Top, ".git")
			case "other":
				folder = gittest.New(t, "other").Top
				gittest.Run(t, folder, "git", "commit", "--quiet", "--allow-empty", "-m", "feat: start")
			case "elsewhere":
				folder = t.TempDir()
			}
			if c.guarded {
				t.Setenv(hooks.ProjectVariable, project.Top)
			}
			ok := true
			var text string
			for _, command := range c.command {
				for i, argument := range command {
					if argument == "<project>" {
						command[i] = project.Top
					}
				}
				text, ok = hooked(t, folder, command...)
				if !ok {
					break
				}
			}
			if ok == c.refused {
				t.Fatalf("refused %v, want %v:\n%s", !ok, c.refused, text)
			}
			if c.refused {
				gittest.Contains(t, text, "can't be changed in this session\nhint:  commit on a branch\n", c.output)
			}
		})
	}
}
