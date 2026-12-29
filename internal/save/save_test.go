// Test of cortex save: a memory with a repo of its own checked, committed and pushed to a local bare repo.
package save_test

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/internal/gittest"
	"cortex/internal/output"
	"cortex/internal/save"
)

const passingCheck = "[repo]\ncheck = \"echo 'overdue: the review of forecast-view'\"\n"

func TestSave(t *testing.T) {
	cases := []struct {
		name string
		// own leaves the memory in the repo's .claude; settings are the user's beyond memory.project.
		own       bool
		settings  string
		arguments []string
		answer    string
		// commit is committed in the memory and not pushed, on branch if it is set, otherwise on main; files are
		// written into it before save.
		commit map[string]string
		branch string
		files  map[string]string
		// unchanged says that the memory's index and work tree are as before; settle waits a second before save.
		unchanged, settle bool
		// withoutIndex removes the memory's index, as in a repo where nothing was ever staged.
		withoutIndex bool
		// staged is what the memory's index holds apart from HEAD afterwards, if it is set.
		staged string
		output []string
		// absent are parts the output must not hold.
		absent    []string
		code      int
		pushed    bool
		committed bool
	}{
		{
			name:   "no memory of its own",
			own:    true,
			output: []string{"weather  main\n\nskipped commit   the memory is the repo's own .claude\n"},
		},
		{
			name:     "committed and pushed after the question, with the check's output",
			settings: passingCheck,
			answer:   "y\n",
			files: map[string]string{
				"projects/weather/log.md":        "two\n",
				"projects/weather/cortex.toml":   "[container]\nextra_mounts = [\"~/hosts\"]\n",
				"projects/weather/exchange/x.sh": "echo\n",
			},
			output: []string{
				"memories  main -> origin/main\n\n", "\n  overdue: the review of forecast-view\n\n",
				"  2 files changed\n    A projects/weather/cortex.toml\n    M projects/weather/log.md\n",
				"warning: projects/weather/cortex.toml changes what a session gets\n  extra_mounts: nothing -> ~/hosts\n",
				"\nPush to origin/main? [y/N] ", "ok      push     origin/main\n",
			},
			committed: true,
			pushed:    true,
		},
		{
			name:     "a commit not pushed on the memory's dev, with a clean work tree, and its widening",
			settings: passingCheck,
			answer:   "y\n",
			branch:   "dev",
			commit: map[string]string{"projects/weather/cortex.toml": "[container]\nextra_mounts = [\"~/.ssh\"]\n" +
				"[repo]\nformat = \"sh format.sh\"\n"},
			output: []string{
				"  1 unpushed commit\n    ", " chore: not pushed\n",
				"warning: projects/weather/cortex.toml changes what a session gets\n  extra_mounts: nothing -> ~/.ssh\n" +
					"warning: projects/weather/cortex.toml changes what runs with your rights\n  format: not set -> sh format.sh\n",
				"\nPush to origin/dev? [y/N] ", "ok      push     origin/dev\n",
			},
			pushed: true,
		},
		{
			name:      "not pushed without a yes",
			settings:  passingCheck,
			files:     map[string]string{"projects/weather/log.md": "two\n"},
			output:    []string{"ok      commit   chore: save\n", "\nPush to origin/main? [y/N] \nAborted.\n"},
			code:      1,
			committed: true,
		},
		{
			name:      "--yes pushes without asking",
			settings:  passingCheck,
			arguments: []string{"--yes"},
			files:     map[string]string{"projects/weather/log.md": "two\n"},
			output:    []string{"ok      push     origin/main\n"},
			absent:    []string{"? [y/N]"},
			committed: true,
			pushed:    true,
		},
		{
			name:      "--dry-run only shows",
			settings:  passingCheck,
			arguments: []string{"--dry-run"},
			files:     map[string]string{"projects/weather/log.md": "two\n", "projects/weather/new.md": "new\n"},
			unchanged: true,
			settle:    true,
			output: []string{
				"warning: the checks don't see new files in a dry run:\n  projects/weather/new.md\n",
				"    M projects/weather/log.md\n    A projects/weather/new.md\n\n  git add --all", "\n  git commit -m 'chore: save'\n  git push\n",
			},
			absent: []string{"? [y/N]"},
		},
		{
			name:      "no flake",
			arguments: []string{"--yes"},
			files:     map[string]string{"projects/weather/log.md": "two\n"},
			output:    []string{"skipped checks   no flake.nix\n", "ok      push     origin/main\n"},
			committed: true,
			pushed:    true,
		},
		{
			name:      "no flake, with --dry-run and a new file",
			arguments: []string{"--dry-run"},
			files:     map[string]string{"projects/weather/new.md": "new\n"},
			unchanged: true,
			output:    []string{"skipped checks   no flake.nix\n", "\n    A projects/weather/new.md\n"},
			absent:    []string{"doesn't see new files"},
		},
		{
			name:         "--dry-run in a memory without an index",
			arguments:    []string{"--dry-run"},
			files:        map[string]string{"projects/weather/new.md": "new\n"},
			withoutIndex: true,
			unchanged:    true,
			output:       []string{"skipped checks   no flake.nix\n", "\n    A projects/weather/new.md\n"},
		},
		{
			name:      "a failing check",
			settings:  "[repo]\ncheck = \"echo 'log.md: no date'; exit 1\"\n",
			arguments: []string{"--yes"},
			files:     map[string]string{"projects/weather/log.md": "two\n"},
			output:    []string{"failed  checks   echo 'log.md: no date'; exit 1 exited with 1\n\n  log.md: no date\n"},
			staged:    "projects/weather/log.md",
			code:      1,
		},
		{
			name: "a new file, which a check of what git tracks sees",
			// grep fails if it finds nothing, and ! turns that around
			settings:  "[repo]\ncheck = \"! git ls-files -z | xargs -0 grep -n broken\"\n",
			arguments: []string{"--yes"},
			files:     map[string]string{"projects/weather/new.md": "broken\n"},
			output:    []string{"failed  checks   ! git ls-files -z | xargs -0 grep -n broken exited with 1\n\n  projects/weather/new.md:1:broken\n"},
			staged:    "projects/weather/new.md",
			code:      1,
		},
		{
			name:      "a key, with the commit taken back",
			settings:  passingCheck,
			arguments: []string{"--yes"},
			files:     map[string]string{"projects/weather/aws.txt": gittest.LeakedKey},
			output: []string{
				"failed  keys     1 leak found\n\n  ", " projects/weather/aws.txt:1  aws-access-token\n",
				"\nwarning: commit undone; the files are unchanged\n",
			},
			absent: []string{"hint:"},
			code:   1,
		},
		{
			name:      "a key in an earlier commit not pushed",
			settings:  passingCheck,
			arguments: []string{"--yes"},
			commit:    map[string]string{"projects/weather/aws.txt": gittest.LeakedKey},
			files:     map[string]string{"projects/weather/log.md": "two\n"},
			output: []string{
				"failed  keys     1 leak found\n", "\nwarning: commit undone; the files are unchanged\n",
				"hint:  git rebase -i ", "~1\n",
			},
			code: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gittest.Isolate(t)
			remote := gittest.Bare(t)
			memories := gittest.New(t, "memories")
			memories.Git("remote", "add", "origin", remote)
			memories.Commit("feat: start", map[string]string{"projects/weather/log.md": "one\n"})
			memories.Git("push", "--quiet", "--set-upstream", "origin", "main")
			branch := "main"
			if c.branch != "" {
				branch = c.branch
				memories.Git("switch", "--quiet", "-c", branch)
				memories.Git("push", "--quiet", "--set-upstream", "origin", branch)
			}
			if c.commit != nil {
				memories.Commit("chore: not pushed", c.commit)
			}
			memories.Write(c.files)
			if c.withoutIndex {
				if err := os.Remove(filepath.Join(memories.Top, memories.Git("rev-parse", "--git-path", "index"))); err != nil {
					t.Fatal(err)
				}
			}
			user := c.settings
			if !c.own {
				user += "[memory]\nproject = \"" + memories.Top + "/projects/{repo}\"\n"
			}
			gittest.UserSettings(t, user)
			weather := gittest.New(t, "weather")
			t.Chdir(weather.Top)

			if c.settle {
				// a change made in the second of the commit, and save a second later, as a person would run it
				time.Sleep(time.Second)
			}
			// without optional locks, git status leaves the index as it is
			status := func() string { return memories.Git("--no-optional-locks", "status", "--porcelain") }
			statusBefore := status()
			before := memories.Git("rev-parse", "HEAD")
			remoteBefore := gittest.Run(t, remote, "git", "rev-parse", branch)
			var out bytes.Buffer
			p := &output.Printer{Asks: true, Out: &out, Err: &out, In: bufio.NewReader(strings.NewReader(c.answer))}
			code := save.Run(p, c.arguments)
			text := out.String()
			for _, part := range c.output {
				if !strings.Contains(text, part) {
					t.Errorf("no %q in\n%s", part, text)
				}
			}
			for _, part := range c.absent {
				if strings.Contains(text, part) {
					t.Errorf("%q in\n%s", part, text)
				}
			}
			after := memories.Git("rev-parse", "HEAD")
			remoteAfter := gittest.Run(t, remote, "git", "rev-parse", branch)
			if remoteAfter != remoteBefore && remoteAfter != after {
				t.Errorf("the remote has %s, neither what it had nor HEAD", remoteAfter)
			}
			pushed := remoteAfter != remoteBefore
			if code != c.code || (after != before) != c.committed || pushed != c.pushed {
				t.Errorf("exit %d, committed %v, pushed %v:\n%s", code, after != before, pushed, text)
			}
			if c.unchanged && status() != statusBefore {
				t.Errorf("the memory's status changed from %q to %q", statusBefore, status())
			}
			if staged := memories.Git("diff", "--cached", "--name-only"); c.staged != "" && staged != c.staged {
				t.Errorf("the memory's index holds %q apart from HEAD, want %q", staged, c.staged)
			}
			if c.committed && memories.Git("ls-tree", "-r", "--name-only", "HEAD", "projects/weather/exchange") != "" {
				t.Errorf("exchange/ was committed")
			}
			for path, content := range c.files {
				if memories.Read(path) != content {
					t.Errorf("%s changed", path)
				}
			}
		})
	}
}
