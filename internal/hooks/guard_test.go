// Test of reference-transaction.
package hooks_test

import (
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/gittest"
	"cortex/internal/hooks"
)

func TestReferenceTransaction(t *testing.T) {
	const moved = " can't be removed or redirected in a session\n"
	commit := []string{"commit", "--allow-empty", "-m", "feat: x"}
	cases := []struct {
		name              string
		remoteDefault     string
		withoutRemoteHead bool
		mistaken          bool
		in                string
		inSession         bool
		command           [][]string
		refused           bool
		output            string
	}{
		{name: "a commit on main", in: "project", inSession: true, command: [][]string{{"switch", "--quiet", "main"}, commit}, refused: true, output: "error: main can't be changed in this session\n"},
		{name: "a commit on main, with a mistake in the project's file", remoteDefault: "main", mistaken: true, in: "project", inSession: true, command: [][]string{{"switch", "--quiet", "main"}, commit}, refused: true, output: mistakeWarning + "error: main can't be changed in this session\n"},
		{name: "a tag with a mistake in the project's file", remoteDefault: "main", mistaken: true, in: "project", inSession: true, command: [][]string{{"tag", "v0.1.0"}}, refused: true},
		{name: "a tag", in: "project", inSession: true, command: [][]string{{"tag", "v0.1.0"}}, refused: true},
		{name: "an annotated tag", in: "project", inSession: true, command: [][]string{{"tag", "-a", "-m", "v0.1.0", "v0.1.0"}}, refused: true},
		{name: "main moved", in: "project", inSession: true, command: [][]string{{"branch", "--force", "main", "work"}}, refused: true},
		{name: "main reset", in: "project", inSession: true, command: [][]string{{"switch", "--quiet", "main"}, {"reset", "--hard", "work"}}, refused: true},
		{name: "main moved from inside the git directory", in: "git directory", inSession: true, command: [][]string{{"update-ref", "refs/heads/main", "work"}}, refused: true},
		{name: "a commit on another branch", in: "project", inSession: true, command: [][]string{commit}},
		{name: "a merge and a reset on another branch", in: "project", inSession: true, command: [][]string{
			{"merge", "--quiet", "--no-ff", "-m", "Merge branch 'main'", "main"}, {"reset", "--quiet", "--hard", "HEAD~1"},
		}},
		{name: "without the variable", in: "project", command: [][]string{{"switch", "--quiet", "main"}, commit}},
		{name: "another repo", in: "other", inSession: true, command: [][]string{commit}},
		{name: "a clone", in: "elsewhere", inSession: true, command: [][]string{{"clone", "--quiet", "--branch", "main", "<project>", "clone"}}},

		{name: "a commit on trunk, the default branch", remoteDefault: "trunk", in: "project", inSession: true, command: [][]string{{"switch", "--quiet", "trunk"}, commit}, refused: true, output: "error: trunk can't be changed in this session\n"},
		{name: "a commit on trunk from a linked worktree", remoteDefault: "trunk", in: "worktree", inSession: true, command: [][]string{commit}, refused: true},
		{name: "trunk moved from inside the git directory", remoteDefault: "trunk", in: "git directory", inSession: true, command: [][]string{{"update-ref", "refs/heads/trunk", "work"}}, refused: true},
		{name: "a commit on main where trunk is the default branch", remoteDefault: "trunk", in: "project", inSession: true, command: [][]string{{"switch", "--quiet", "main"}, commit}},
		{name: "origin/HEAD to another branch", remoteDefault: "trunk", in: "project", inSession: true, command: [][]string{{"remote", "set-head", "origin", "main"}}, refused: true, output: "error: origin/HEAD" + moved},
		{name: "origin/HEAD to a local branch", remoteDefault: "trunk", in: "project", inSession: true, command: [][]string{{"symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/trunk"}}, refused: true, output: "error: origin/HEAD" + moved},
		{name: "origin/HEAD to a commit", remoteDefault: "trunk", in: "project", inSession: true, command: [][]string{{"update-ref", "--no-deref", "refs/remotes/origin/HEAD", "work"}}, refused: true, output: "error: origin/HEAD" + moved},
		{name: "origin/HEAD deleted", remoteDefault: "main", in: "project", inSession: true, command: [][]string{{"remote", "set-head", "origin", "--delete"}}, refused: true, output: "error: origin/HEAD" + moved},
		{name: "a missing origin/HEAD that would name another branch than main", remoteDefault: "trunk", withoutRemoteHead: true, in: "project", inSession: true, command: [][]string{{"fetch", "--quiet", "origin"}}, refused: true, output: "error: origin/HEAD isn't set, and can't be set in a session\nhint:  git remote set-head origin --auto\n"},
		{name: "a missing origin/HEAD that names main", remoteDefault: "main", withoutRemoteHead: true, in: "project", inSession: true, command: [][]string{{"fetch", "--quiet", "origin"}, {"rev-parse", "origin/HEAD"}}},
		{name: "origin/main to another branch", remoteDefault: "main", in: "project", inSession: true, command: [][]string{{"symbolic-ref", "refs/remotes/origin/main", "refs/remotes/origin/trunk"}}, refused: true, output: "error: origin/main" + moved},
		{name: "origin/main to another branch without origin/HEAD", remoteDefault: "main", withoutRemoteHead: true, in: "project", inSession: true, command: [][]string{{"symbolic-ref", "refs/remotes/origin/main", "refs/remotes/origin/trunk"}}, refused: true, output: "error: origin/main" + moved},
		{name: "origin removed", remoteDefault: "main", in: "project", inSession: true, command: [][]string{{"remote", "remove", "origin"}}, refused: true, output: "error: origin/HEAD" + moved},
		{name: "origin under another name", remoteDefault: "main", in: "project", inSession: true, command: [][]string{{"remote", "rename", "origin", "upstream"}}, refused: true, output: "error: origin/HEAD" + moved},
		{name: "origin's branches packed, which removes their files", remoteDefault: "main", in: "project", inSession: true, command: [][]string{{"pack-refs", "--include=refs/remotes/*"}}},
		{name: "a fetch of the default branch", remoteDefault: "trunk", in: "project", inSession: true, command: [][]string{
			{"update-ref", "refs/remotes/origin/trunk", "work"}, {"fetch", "--quiet", "origin"}, {"diff", "--quiet", "origin/trunk", "trunk"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			project := setup(t, "")
			if c.mistaken {
				project.Commit("chore: a setting", mistakenFile)
			}
			project.Git("branch", "trunk")
			if c.remoteDefault != "" {
				project.AddOrigin(c.remoteDefault)
				if c.withoutRemoteHead {
					project.Git("remote", "set-head", "origin", "--delete")
				}
			}
			project.Git("switch", "--quiet", "-c", "work")
			project.Commit("feat: work", map[string]string{"work.txt": "work\n"})
			folder := project.Top
			switch c.in {
			case "worktree":
				folder = filepath.Join(t.TempDir(), "on-trunk")
				project.Git("worktree", "add", "--quiet", folder, "trunk")
			case "git directory":
				folder = filepath.Join(project.Top, ".git")
			case "other":
				folder = gittest.New(t, "other").Top
				gittest.Run(t, folder, "git", "commit", "--quiet", "--allow-empty", "-m", "feat: start")
			case "elsewhere":
				folder = t.TempDir()
			}
			if c.inSession {
				t.Setenv(hooks.ProjectVariable, project.Top)
			}
			ok := true
			var text string
			for i, command := range c.command {
				for i, argument := range command {
					if argument == "<project>" {
						command[i] = project.Top
					}
				}
				text, ok = gitWithHooks(t, folder, command...)
				if !ok {
					if i < len(c.command)-1 {
						t.Fatalf("git %s failed:\n%s", command[0], text)
					}
					break
				}
			}
			if ok == c.refused {
				t.Fatalf("refused %v, want %v:\n%s", !ok, c.refused, text)
			}
			if c.refused {
				gittest.Contains(t, text, " session\n", c.output)
				if hint := strings.Contains(text, " session\nhint:  "); hint == strings.HasSuffix(c.output, moved) {
					t.Errorf("a hint: %v\n%s", hint, text)
				}
			}
		})
	}
}
