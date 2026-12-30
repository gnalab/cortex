// Test of reference-transaction.
package hooks_test

import (
	"os/exec"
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
		projectIs         string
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

		{name: "a commit on main, the project a linked worktree", projectIs: "a linked worktree", in: "project", inSession: true, command: [][]string{{"switch", "--quiet", "main"}, commit}, refused: true, output: "error: main can't be changed in this session\n"},
		{name: "a tag from inside the linked worktree that is the project", projectIs: "a linked worktree", in: "the project's folder", inSession: true, command: [][]string{{"tag", "v0.1.0"}}, refused: true},
		{name: "main moved from another linked worktree than the project", projectIs: "a linked worktree", in: "worktree", inSession: true, command: [][]string{{"update-ref", "refs/heads/main", "work"}}, refused: true},
		{name: "main moved where the git directory lies elsewhere", projectIs: "a repo with its git directory elsewhere", in: "project", inSession: true, command: [][]string{{"update-ref", "refs/heads/main", "work"}}, refused: true},
		{name: "main moved in a submodule", projectIs: "a submodule", in: "project", inSession: true, command: [][]string{{"update-ref", "refs/heads/main", "work"}}, refused: true},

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
			named := project.Top
			switch c.projectIs {
			case "a linked worktree":
				named = filepath.Join(t.TempDir(), "linked")
				project.Git("worktree", "add", "--quiet", "--detach", named)
			case "a repo with its git directory elsewhere":
				project.Git("init", "--quiet", "--separate-git-dir", filepath.Join(t.TempDir(), "weather.git"))
			case "a submodule":
				above := filepath.Dir(project.Top)
				gittest.Run(t, above, "git", "init", "--quiet")
				gittest.Run(t, above, "git", "submodule", "--quiet", "add", project.Top, "weather")
				gittest.Run(t, above, "git", "submodule", "--quiet", "absorbgitdirs")
			}
			folder := project.Top
			switch c.in {
			case "the project's folder":
				folder = named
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
				t.Setenv(hooks.ProjectVariable, named)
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

func TestProjectUnknown(t *testing.T) {
	for _, c := range []struct{ name, reason string }{
		{"a missing folder", "cannot change to"},
		{"a folder without a repo", "not a git repository"},
		{"a command in a repo that git can't read", "unreadable"},
	} {
		for _, in := range []string{"project", "other"} {
			t.Run(c.name+", in "+in, func(t *testing.T) {
				project := setup(t, "")
				repo := project
				if in == "other" {
					repo = gittest.New(t, "other")
					repo.Commit("feat: start", nil)
				}
				named := filepath.Join(t.TempDir(), "weather")
				switch c.name {
				case "a folder without a repo":
					gittest.Write(t, filepath.Join(named, "README.md"), "# weather\n")
				case "a command in a repo that git can't read":
					named = project.Top
					real, err := exec.LookPath("git")
					if err != nil {
						t.Fatal(err)
					}
					// the call for the project's folder starts with -C, so that one still answers
					gittest.StandIn(t, "git", `case "$*" in rev-parse*--git-common-dir) echo unreadable >&2; exit 1 ;; esac
exec `+real+` "$@"`)
					// git puts this folder in front of PATH for a hook
					standIn, _ := exec.LookPath("git")
					t.Setenv("GIT_EXEC_PATH", filepath.Dir(standIn))
				}
				t.Setenv(hooks.ProjectVariable, named)
				before := repo.State("")
				for _, command := range [][]string{{"update-ref", "-d", "refs/heads/main"}, {"tag", "v0.1.0"}} {
					text, ok := gitWithHooks(t, repo.Top, command...)
					if ok {
						t.Errorf("git %s wasn't refused", command[0])
					}
					gittest.ContainsWrapped(t, text, "error: can't tell whether this is the repo of CORTEX_PROJECT: git ")
					gittest.Contains(t, text, c.reason)
				}
				if after := repo.State(""); after != before {
					t.Errorf("before:\n%s\nafter:\n%s", before, after)
				}
				if text, ok := gitWithHooks(t, repo.Top, "switch", "--quiet", "-c", "work"); !ok {
					t.Errorf("another branch was refused:\n%s", text)
				}
			})
		}
	}
}
