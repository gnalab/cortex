// Test of cortex merge: a branch or a pull request from GitHub into dev of a local bare repo, after the check.
package merge_test

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/forgetest"
	"cortex/internal/gittest"
	"cortex/internal/merge"
	"cortex/internal/output"
	"cortex/internal/settings"
)

const (
	forecast = "one\ntwo\nthree\n"
	// marker in a check is replaced by the path of a file that tells whether the check ran.
	marker = "MARKER"
)

func TestMerge(t *testing.T) {
	cases := []struct {
		name string
		// check is repo.check, status memory.status_command.
		check, status string
		// work makes the branch forecast-view, or the pull request #5 on GitHub, and moves dev on if the case needs it.
		work      func(weather *gittest.Repo, github *forgetest.GitHub)
		arguments []string
		answer    string
		output    []string
		// absent are parts the output must not hold.
		absent []string
		code   int
		// dev is what origin's dev holds afterwards, where it changed; unchanged says that nothing changed at all.
		dev       map[string]string
		unchanged bool
		// checked tells whether the check ran.
		checked bool
		// pull says that dev's new commit merges the pull request's last commit, as it is.
		pull bool
		// local takes the remote away before the run, so dev is the local branch; dev is then the files checked out.
		local bool
	}{
		{
			name:      "a branch on top of dev, after the question",
			check:     "touch " + marker,
			status:    `printf 'review of %s %s: clean\n'`,
			work:      branch(false),
			arguments: []string{"forecast-view"},
			answer:    "y\n",
			output: []string{"weather  forecast-view -> dev, 1 commit\n\nok      status   review of weather forecast-view: clean\n",
				" feat: a louder forecast\n  1 file changed, 1 insertion, 1 deletion\n\nMerge into dev? [y/N] ",
				"ok      merge    dev is now at ", "ok      delete   forecast-view\n"},
			dev:     map[string]string{"forecast.txt": "one\nTWO\nthree\n", "README.md": "weather\n"},
			checked: true,
		},
		{
			name:      "a branch behind dev is rebased, with --yes, and a status that isn't clean",
			status:    `f() { echo "$2: the review has 2 findings"; return 1; }; f`,
			work:      branch(true),
			arguments: []string{"forecast-view", "--yes"},
			output: []string{"warning: memory.status_command exited with 1\n  forecast-view: the review has 2 findings\n",
				"ok      rebase   onto origin/dev\n", "ok      merge    dev is now at "},
			absent: []string{"? [y/N]"},
			dev:    map[string]string{"forecast.txt": "one\nTWO\nthree\n", "README.md": "weather, by the hour\n"},
		},
		{
			name: "a conflict",
			work: func(weather *gittest.Repo, _ *forgetest.GitHub) {
				branch(false)(weather, nil)
				weather.OnDev("feat: more on dev", map[string]string{"forecast.txt": "one\n2\nthree\n"})
			},
			arguments: []string{"forecast-view", "--yes"},
			output: []string{"error: forecast-view conflicts with dev in forecast.txt\n" +
				"hint:  git rebase origin/dev\n"},
			code:      1,
			unchanged: true,
		},
		{
			name:      "two branches are a wrong call",
			work:      branch(false),
			arguments: []string{"forecast-view", "dev"},
			output: []string{"error: merge takes a branch or the number of a pull request, --yes and --dry-run\n" +
				"usage: cortex merge [<branch> | <pull request number>] [--yes] [--dry-run]\n"},
			code:      2,
			unchanged: true,
		},
		{
			name:      "a failing check",
			check:     "touch " + marker + "; echo 'forecast.txt: TWO is shouted'; exit 1",
			work:      branch(false),
			arguments: []string{"forecast-view", "--yes"},
			output:    []string{"failed  checks   touch ", " exited with 1\n\n  forecast.txt: TWO is shouted\n"},
			code:      1,
			unchanged: true,
			checked:   true,
		},
		{
			name:  "a branch that removes the flake dev has fails, since nothing would be checked",
			check: settings.DefaultCheck,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				withFlake(weather, github)
				weather.Git("branch", "forecast-view", weather.CommitOn("main", "chore: no flake",
					map[string]string{settings.FlakeFile: gittest.Removed}))
			},
			arguments: []string{"forecast-view", "--yes"},
			output:    []string{"failed  checks   flake.nix removed\n\n  the checks need it\n"},
			code:      1,
			unchanged: true,
		},
		{
			name: "a branch that widens what a session gets shows it before the question; another cortex.toml doesn't count",
			work: func(weather *gittest.Repo, _ *forgetest.GitHub) {
				weather.Git("branch", "forecast-view", weather.CommitOn("main", "chore: more for the session",
					map[string]string{".claude/" + settings.FileName: "[container]\nextra_mounts = [\"~/.ssh\"]\nextra_packages = [\"nmap\"]\n",
						"testdata/" + settings.FileName: "[container\nnot toml\n"}))
			},
			arguments: []string{"forecast-view"},
			answer:    "y\n",
			output: []string{"warning: .claude/cortex.toml changes what a session gets\n  extra_mounts: nothing -> ~/.ssh\n" +
				"  extra_packages: nothing -> nmap\n\nMerge into dev? [y/N] "},
			dev: map[string]string{".claude/" + settings.FileName: "[container]\nextra_mounts = [\"~/.ssh\"]\nextra_packages = [\"nmap\"]\n",
				"testdata/" + settings.FileName: "[container\nnot toml\n"},
		},
		{
			name:      "no changes nothing",
			work:      branch(true),
			arguments: []string{"forecast-view"},
			answer:    "n\n",
			output:    []string{"Merge into dev? [y/N] Aborted.\n"},
			code:      1,
			unchanged: true,
		},
		{
			name:      "--dry-run changes nothing",
			work:      branch(true),
			arguments: []string{"--dry-run", "forecast-view"},
			output:    []string{" feat: a louder forecast\n  1 file changed, 1 insertion, 1 deletion\n\n  git push origin ", ":refs/heads/dev\n  git branch -D forecast-view\n"},
			absent:    []string{"? [y/N]"},
			unchanged: true,
		},
		{
			name:  "a pull request based on main merges into dev, which moved on, after a question also with --yes",
			check: "grep -qx four forecast.txt && touch " + marker,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				// the check runs on the files the change shows, without a filter of the owner's that the pull request names
				weather.Git("config", "--global", "filter.hide.smudge", "sed s/four/hidden/")
				openPull(weather, github, map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n",
					".gitattributes": "forecast.txt filter=hide\n"})
				weather.OnDev("feat: more on dev", map[string]string{"README.md": "weather, by the hour\n"})
			},
			arguments: []string{"5", "--yes"},
			answer:    "y\n",
			output: []string{
				// the number is a link, which a log shows with its address
				"weather  #5, http://127.0.0.1:", "/owner/weather/pull/5 by @contributor -> dev, 1 commit\n  Four lines\n\n  ",
				" feat: four lines\n    Author: Contributor <contributor@example.org>\n  2 files changed, 2 insertions\n",
				"\nforecast.txt  +1 -0\n@@ -1,3 +1,4 @@\n one\n two\n three\n+four\n\nRun checks and merge #5 into dev? [y/N] ",
				"ok      merge    dev is now at ",
			},
			dev:     map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n", "README.md": "weather, by the hour\n"},
			checked: true,
			pull:    true,
		},
		{
			name:  "a pull request into dev checked out here, without a remote, writes its files without the owner's filter",
			local: true,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				weather.Git("config", "--global", "filter.hide.smudge", "sed s/four/hidden/")
				openPull(weather, github, map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n",
					".gitattributes": "forecast.txt filter=hide\n"})
				weather.Git("switch", "--quiet", "--no-track", "-c", "dev", "origin/dev")
			},
			arguments: []string{"5"},
			answer:    "y\n",
			output:    []string{"Run checks and merge #5 into dev? [y/N] ", "ok      merge    dev is now at "},
			dev:       map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n"},
			pull:      true,
		},
		{
			name:  "a pull request that changes the lines dev changed",
			check: "touch " + marker,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				openPull(weather, github, map[string]string{"forecast.txt": "one\nzwei\nthree\n"})
				weather.OnDev("feat: more on dev", map[string]string{"forecast.txt": "one\n2\nthree\n"})
			},
			arguments: []string{"5"},
			output:    []string{"error: #5 conflicts with dev in forecast.txt\n"},
			absent:    []string{"hint:"},
			code:      1,
			unchanged: true,
		},
		{
			name:  "a pull request that removes the flake dev has fails, since nothing would be checked",
			check: settings.DefaultCheck,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				withFlake(weather, github)
				openPull(weather, github, map[string]string{settings.FlakeFile: gittest.Removed,
					"forecast.txt": "one\ntwo\nthree\nfour\n"})
			},
			arguments: []string{"5"},
			answer:    "y\n",
			output:    []string{"Run checks and merge #5 into dev? [y/N] ", "failed  checks   flake.nix removed\n"},
			code:      1,
			unchanged: true,
		},
		{
			name:  "no to a pull request, with --yes, runs nothing of it",
			check: "touch " + marker,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				openPull(weather, github, map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n"})
			},
			arguments: []string{"5", "--yes"},
			answer:    "n\n",
			output:    []string{"Run checks and merge #5 into dev? [y/N] Aborted.\n"},
			code:      1,
			unchanged: true,
		},
		{
			name:  "--dry-run with a pull request runs nothing of it",
			check: "touch " + marker,
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				openPull(weather, github, map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n"})
			},
			arguments: []string{"5", "--dry-run"},
			output:    []string{"+four\n", "\n  git push origin '<merge>:refs/heads/dev'\n"},
			unchanged: true,
		},
		{
			name: "a stranger's pull request hides nothing: invisible characters, what files and settings of the repo and the owner hide, quoted names, and warns of what runs",
			work: func(weather *gittest.Repo, github *forgetest.GitHub) {
				weather.Commit("chore: attributes and a submodule", map[string]string{".gitattributes": "*.sh -diff\n",
					".gitmodules": "[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n\tignore = all\n"})
				// each setting of the repo and the owner that would hide a part of the change, or change its form
				attributes := filepath.Join(os.Getenv("HOME"), "attributes")
				os.WriteFile(attributes, []byte("*.lock binary\n"), 0o644)
				info := filepath.Join(weather.Top, weather.Git("rev-parse", "--git-path", "info/attributes"))
				os.WriteFile(info, []byte("*.md -diff\n"), 0o644)
				for name, value := range map[string]string{"diff.noprefix": "true", "diff.ignoreSubmodules": "all",
					"diff.submodule": "log", "core.quotePath": "false", "color.diff": "always"} {
					weather.Git("config", name, value)
				}
				for name, value := range map[string]string{"core.attributesFile": attributes, "core.bigFileThreshold": "10",
					"diff.renames": "false"} {
					weather.Git("config", "--global", name, value)
				}
				weather.Git("push", "--quiet", "origin", "main", "main:dev")
				weather.Git("push", "--quiet", github.Repo, "main")
				head := weather.CommitOn("main", "feat: run it\u200b\n\nFixes #9\u200b\nand more", map[string]string{
					"run.sh": "echo hi\u200b there\n", "logo.png": "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", "h\u00e4.txt": "one\n",
					"say \"hi\"\n.txt": "two\n", "sub": gittest.Gitlink(weather.Git("rev-parse", "main")), "package.lock": "lock = 1\n",
					"notes.md": "a note\n", "forecast.txt": gittest.Removed, "forecast-days.txt": forecast,
					".github/workflows/ci.yml": "on: push\n", settings.FlakeFile: "{ outputs = _: { }; }\n",
					settings.FlakeLockFile:         "{}\n",
					".claude/" + settings.FileName: "[container]\nextra_mounts = [\"~/.ssh\"]\n[repo]\ncheck = \"sh run.sh; true\"\n",
					// a NUL makes git call a script binary, which the check could still run
					"check.sh": gittest.Executable("echo checking\n# \x00\n")}, gittest.Contributor)
				// two commits as someone could write them: one that names another encoding, one with a NUL in its body
				tree := weather.Git("rev-parse", head+"^{tree}")
				written := func(parent, headers, message string) string {
					path := filepath.Join(os.Getenv("HOME"), "commit")
					identity := gittest.Contributor + " 1798376700 +0100\n"
					os.WriteFile(path, []byte("tree "+tree+"\nparent "+parent+"\nauthor "+identity+"committer "+identity+
						headers+"\n"+message), 0o644)
					return weather.Git("hash-object", "-t", "commit", "-w", "--literally", path)
				}
				encoded := written(head, "encoding UTF-16LE\n", "feat: a!\n\nFixes #12\n")
				head = written(encoded, "", "feat: nul\n\nfirst\x00\nFixes #13 after nul\n")
				github.Pull(5, "Run\u200b it", "contributor", "run\u200d-it", head, weather.Top)
				github.Close(5)
			},
			arguments: []string{"5", "--dry-run"},
			output: []string{"/owner/weather/pull/5 by @contributor -> dev, 3 commits\n  Run\\u200b it\n\n  ",
				" feat: nul\n    Author: Contributor <contributor@example.org>\n    first\\x00\n    Fixes #13 after nul\n  ",
				" feat: a!\n    Author: Contributor <contributor@example.org>\n    Fixes #12\n  ",
				" feat: run it\\u200b\n    Author: Contributor <contributor@example.org>\n    Fixes #9\\u200b\n    and more\n" +
					"  13 files changed, 13 insertions\n\n",
				"\nlogo.png  binary, 16 bytes, new, not executable\n  git show ", ":logo.png | cat -v\n",
				"\ncheck.sh  binary, 18 bytes, new, executable\n  git show ", ":check.sh | cat -v\n",
				"\nrun.sh  +1 -0, new, mode 100644\n@@ -0,0 +1 @@\n+echo hi\\u200b there\n", "\nh\u00e4.txt  +1 -0, new, mode 100644\n",
				"\nsay \"hi\"\\x0a.txt  +1 -0, new, mode 100644\n", "\nsub  +1 -0, new, mode 160000\n",
				"+Subproject commit ", "\npackage.lock  +1 -0, new, mode 100644\n", "+lock = 1\n",
				"\nnotes.md  +1 -0, new, mode 100644\n", "+a note\n", "\nforecast-days.txt  +0 -0, renamed from forecast.txt\n",
				"\nwarning: pull request #5 is closed\nwarning: run.sh:1 has hidden characters, shown as escapes\n" +
					"warning: check.sh becomes executable\n" +
					"warning: .github/workflows/ci.yml changes, which runs on your runner\n" +
					"warning: flake.lock changes, which the checks use\n" +
					"warning: flake.nix changes, which the checks run\n" +
					"warning: .claude/cortex.toml changes what a session gets\n  extra_mounts: nothing -> ~/.ssh\n" +
					"warning: .claude/cortex.toml changes what runs with your rights\n  check: not set -> sh run.sh; true\n" +
					"warning: 2 binary files not shown; the checks may run them\n",
				"'Merge pull request #5 from\n  contributor/run\\u200d-it'\n", "\n  git push origin '<merge>:refs/heads/dev'\n"},
			absent:    []string{"? [y/N]"},
			unchanged: true,
		},
		{
			name: "a number that is also a branch",
			work: func(weather *gittest.Repo, _ *forgetest.GitHub) {
				weather.Git("branch", "5")
			},
			arguments: []string{"5", "--yes"},
			output:    []string{"error: 5 is both a branch and a pull request number\n"},
			absent:    []string{"hint:"},
			code:      1,
			unchanged: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gittest.Isolate(t)
			weather, remote := gittest.WithOrigin(t, "weather", map[string]string{"README.md": "weather\n", "forecast.txt": forecast})
			github := forgetest.NewGitHub(t, "owner", "weather")
			weather.Git("push", "--quiet", github.Repo, "main")
			ran := filepath.Join(t.TempDir(), "ran")
			check := c.check
			if check == "" {
				check = "true"
			}
			gittest.UserSettings(t, fmt.Sprintf("[repo]\ncheck = %q\n[memory]\nstatus_command = %q\n[forge]\nowner = \"owner\"\n",
				strings.ReplaceAll(check, marker, ran), c.status))
			c.work(weather, github)
			weather.Git("fetch", "--quiet", "origin")
			devs := remote
			if c.local {
				weather.Git("remote", "remove", "origin")
				devs = weather.Top
			}
			devBefore := gittest.Run(t, devs, "git", "rev-parse", "dev")
			before := weather.State(remote)
			t.Chdir(weather.Top)

			var out bytes.Buffer
			p := &output.Printer{Asks: true, Out: &out, Err: &out, In: bufio.NewReader(strings.NewReader(c.answer))}
			code := merge.Run(p, c.arguments)
			text := out.String()
			gittest.Contains(t, text, c.output...)
			for _, part := range c.absent {
				if strings.Contains(text, part) {
					t.Errorf("%q in\n%s", part, text)
				}
			}
			if strings.ContainsAny(text, "\u200b\u200d") {
				t.Errorf("an invisible character passed as it is:\n%q", text)
			}
			if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "cortex-apart-*")); len(left) > 0 {
				t.Errorf("the git dir apart is still there: %q", left)
			}
			if code != c.code {
				t.Errorf("exit %d:\n%s", code, text)
			}
			if _, err := os.Stat(ran); (err == nil) != c.checked {
				t.Errorf("the check ran: %v", err == nil)
			}
			if c.unchanged {
				if after := weather.State(remote); after != before {
					t.Errorf("changed from\n%s\nto\n%s", before, after)
				}
				return
			}
			for path, content := range c.dev {
				if got := gittest.Run(t, devs, "git", "show", "dev:"+path) + "\n"; got != content {
					t.Errorf("dev's %s is %q, want %q", path, got, content)
				}
				if c.local && weather.Read(path) != content {
					t.Errorf("the checked out %s is %q, want %q", path, weather.Read(path), content)
				}
			}
			if status := weather.Git("status", "--porcelain"); c.local && status != "" {
				t.Errorf("the checkout of dev differs from dev: %s", status)
			}
			if weather.Git("branch", "--list", "forecast-view") != "" {
				t.Errorf("forecast-view is still there")
			}
			if c.pull {
				parents := gittest.Run(t, devs, "git", "log", "-1", "--format=%P%n%s%n%an", "dev")
				head := gittest.Run(t, github.Repo, "git", "rev-parse", "refs/pull/5/head")
				want := devBefore + " " + head + "\nMerge pull request #5 from contributor/four-lines\nTest"
				if parents != want {
					t.Errorf("dev's commit is\n%s\nwant\n%s", parents, want)
				}
			}
		})
	}
}

// branch makes forecast-view from dev, and moves dev on in another file if behind is set.
func branch(behind bool) func(weather *gittest.Repo, _ *forgetest.GitHub) {
	return func(weather *gittest.Repo, _ *forgetest.GitHub) {
		weather.Git("branch", "forecast-view", "main")
		weather.Git("switch", "--quiet", "forecast-view")
		weather.Commit("feat: a louder forecast", map[string]string{"forecast.txt": "one\nTWO\nthree\n"})
		weather.Git("switch", "--quiet", "main")
		if behind {
			weather.OnDev("feat: more on dev", map[string]string{"README.md": "weather, by the hour\n"})
		}
	}
}

// withFlake commits a flake on main, and has it on origin's dev and GitHub's main.
func withFlake(weather *gittest.Repo, github *forgetest.GitHub) {
	weather.Commit("chore: a flake", map[string]string{settings.FlakeFile: "{ outputs = _: { }; }\n"})
	weather.Git("push", "--quiet", "origin", "main", "main:dev")
	weather.Git("push", "--quiet", github.Repo, "main")
}

// openPull opens #5 on GitHub, a commit of someone else on top of main.
func openPull(weather *gittest.Repo, github *forgetest.GitHub, files map[string]string) {
	head := weather.CommitOn("main", "feat: four lines", files, gittest.Contributor)
	github.Pull(5, "Four lines", "contributor", "four-lines", head, weather.Top)
}
