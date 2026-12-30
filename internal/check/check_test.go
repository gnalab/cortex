// Test of cortex check.
package check_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/check"
	"cortex/internal/gittest"
	"cortex/internal/output"
)

// the file the output goes to, so that a check can show what was printed before it ran
const printedVariable = "PRINTED"

// a variable, so that the command in its row is as wide wherever the tests run
const unevaluatedVariable = "UNEVALUATED"

func TestCheck(t *testing.T) {
	cases := []struct {
		name      string
		check     string
		arguments []string
		isMemory  bool
		// returns more of what the output has to contain
		commits  func(t *testing.T, repo *gittest.Repo) []string
		want     string
		contains []string
		absent   string
		code     int
	}{
		{
			name:  "Nix output with two failed checks",
			check: "cat " + recorded(t, "two-failed.txt") + "; exit 1",
			want: `failed  checks   2 failed, 3 passed

  release
    VERSION: "0.1" is not a version X.Y.Z
  renovate
    renovate.json: baseBranchPatterns is null, it has to be ["dev"]

ok      keys     no leaks found
`,
			code: 1,
		},
		{
			name:  "Nix output with every check passed",
			check: "cat " + recorded(t, "all-passed.txt"),
			want: `ok      checks   5 passed
ok      keys     no leaks found
`,
		},
		{
			name:  "a check Nix couldn't evaluate",
			check: "cat " + recorded(t, "check-not-evaluated.txt") + "; exit 1",
			want: `failed  checks   1 failed, 5 passed

  broken
    the check broken has a mistake

ok      keys     no leaks found
`,
			code: 1,
		},
		{
			name:  "a flake Nix couldn't evaluate, as it is",
			check: `cat "$` + unevaluatedVariable + `"; exit 1`,
			contains: []string{"failed  checks   cat \"$" + unevaluatedVariable + "\"; exit 1 exited with 1\n\n",
				"  error: syntax error, unexpected '='",
				"  21|       public = true;"},
			code: 1,
		},
		{
			name:  "another command's output, as it is when it passes",
			check: "echo 'overdue: the review of forecast-view'",
			want: `ok      checks   echo 'overdue: the review of forecast-view'

  overdue: the review of forecast-view

ok      keys     no leaks found
`,
		},
		{
			name:  "the head, printed before the check runs, and the command in its row",
			check: `cat "$` + printedVariable + `"`,
			want: `ok      checks   cat "$` + printedVariable + `"

  weather  main

ok      keys     no leaks found
`,
		},
		{
			name:  "a command, run in the repo's top folder",
			check: `basename "$PWD"`,
			want: `ok      checks   basename "$PWD"

  weather

ok      keys     no leaks found
`,
		},
		{
			name:      "an argument it doesn't know",
			check:     "echo 'overdue: the review of forecast-view'",
			arguments: []string{"--nonsense"},
			want:      "error: check takes no arguments\nusage: cortex check\n",
			code:      2,
		},
		{
			name:      "the help",
			arguments: []string{"--help"},
			want: `usage: cortex check

Runs the repo's checks and searches the unpushed commits for keys.
Ends with 1 if a check fails or a key is found.
`,
		},
		{
			name:  "a key in a commit that isn't pushed, deleted since",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: clean", map[string]string{"clean.txt": "clean\n"})
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey})
				leaked := repo.Git("rev-parse", "HEAD")
				repo.Git("rm", "--quiet", "aws.txt")
				repo.Git("commit", "--quiet", "-m", "fix: delete")
				return []string{"\n  " + leaked[:7] + " aws.txt:1  aws-access-token\n",
					"\nhint:  git rebase -i " + leaked + "~1\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:     "a key in a memory with a repo of its own, beside one that is pushed",
			check:    "true",
			isMemory: true,
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("chore: an old note", map[string]string{"projects/weather/aws.txt": gittest.LeakedKey})
				repo.Git("push", "--quiet", "origin", "main")
				repo.Commit("chore: a note", map[string]string{"projects/forecast/aws.txt": gittest.LeakedKey})
				leaked := repo.Git("rev-parse", "HEAD")
				return []string{"\n  " + leaked[:7] + " projects/forecast/aws.txt:1  aws-access-token\n",
					"\nhint:  git rebase -i " + leaked + "~1\n"}
			},
			contains: []string{"ok      checks   true\n", "failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "a key whose commit is pushed during the scan, which a rebase would no longer take back",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey})
				scanner, err := exec.LookPath("gitleaks")
				if err != nil {
					t.Fatal(err)
				}
				gittest.StandIn(t, "gitleaks", scanner+" \"$@\"\ncode=$?\nenv -u GIT_DIR git push --quiet origin main\nexit $code")
				return nil
			},
			contains: []string{"failed  keys     1 leak found\n", " aws.txt:1  aws-access-token\n"},
			absent:   "hint:",
			code:     1,
		},
		{
			name:  "a scan that fails, which isn't one without leaks",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("chore: rules", map[string]string{".gitleaks.toml": "[rules\n"})
				return nil
			},
			contains: []string{"failed  keys     scan failed\n", "unable to load gitleaks config"},
			absent:   "ok      keys",
			code:     1,
		},
		{
			name:  "a key that is pushed, with nothing else to search",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey})
				repo.Git("push", "--quiet", "origin", "main")
				return nil
			},
			contains: []string{"ok      keys     no leaks found\n"},
		},
		{
			name:  "a gitleaks that ends without a report",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: clean", map[string]string{"clean.txt": "clean\n"})
				gittest.StandIn(t, "gitleaks", "echo out of memory >&2; exit 2")
				return nil
			},
			contains: []string{"failed  keys     scan failed\n\n  gitleaks exited with 2\n  out of memory\n"},
			code:     1,
		},
		{
			name:  "a gitleaks that fails with an empty report",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				gittest.StandIn(t, "gitleaks", "while test $# -gt 2; do shift; done; echo '[]' > \"$1\"; exit 2")
				return nil
			},
			contains: []string{"failed  keys     scan failed\n\n  gitleaks exited with 2\n"},
			code:     1,
		},
		{
			name:  "a file of an unpushed commit that git can't read",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey})
				object := repo.Git("rev-parse", "HEAD:aws.txt")
				if err := os.Remove(filepath.Join(repo.Top, ".git", "objects", object[:2], object[2:])); err != nil {
					t.Fatal(err)
				}
				return []string{"\n  [git] fatal: unable to read " + object + "\n"}
			},
			contains: []string{"failed  keys     scan failed\n"},
			code:     1,
		},
		{
			name:  "a git log that is killed before its end",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey})
				repo.Commit("feat: clean", map[string]string{"clean.txt": "clean\n"})
				program, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				gittest.StandIn(t, "git", "if test \"$3\" = log; then "+program+" \"$@\" | head -n 12; kill -9 $$; fi\nexec "+program+" \"$@\"")
				return nil
			},
			contains: []string{"failed  keys     scan failed\n\n  git log: signal: killed\n"},
			code:     1,
		},
		{
			name:  "a key that settings and attributes hide from git log",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				attributes := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "git", "attributes")
				for _, path := range []string{attributes, filepath.Join(repo.Top, ".git", "info", "attributes")} {
					gittest.Write(t, path, "* -diff\n")
				}
				for name, value := range map[string]string{"core.bigFileThreshold": "1", "color.diff": "always",
					"format.pretty": "%B"} {
					repo.Git("config", "--global", name, value)
				}
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey, ".gitattributes": "* -diff\n"})
				leaked := repo.Git("rev-parse", "HEAD")
				return []string{"\n  " + leaked[:7] + " aws.txt:1  aws-access-token\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "keys in files that git takes for binary, behind a NUL and in a line of 1 MiB",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: binary", map[string]string{"weather.db": "a\x00\n" + gittest.LeakedKey,
					"rain.db": strings.Repeat("\x00\xff\r", 1<<20/3) + " " + gittest.LeakedKey})
				leaked := repo.Git("rev-parse", "HEAD")
				return []string{"\n  " + leaked[:7] + " weather.db:2  aws-access-token\n", "\n  " + leaked[:7] + " rain.db:1  aws-access-token\n",
					"\nhint:  git rebase -i " + leaked + "~1\n"}
			},
			contains: []string{"failed  keys     2 leaks found\n"},
			code:     1,
		},
		{
			name:  "a key that only a merge brings, in a conflict",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				// gitleaks takes a line with the word commit before a diff for a commit's
				const file = "src/commits.go"
				repo.StartBranch("main")
				repo.Commit("feat: five", map[string]string{file: "five\n"})
				repo.Git("switch", "--quiet", "main")
				repo.Commit("feat: six", map[string]string{file: "six\n"})
				repo.Git("merge", "--quiet", "--no-commit", "--strategy-option=ours", gittest.Branch)
				repo.Commit("merge", map[string]string{file: gittest.LeakedKey})
				leaked := repo.Git("rev-parse", "HEAD")
				return []string{"\n  " + leaked[:7] + " " + file + ":1  aws-access-token\n", "\nhint:  git rebase -i " + leaked + "~1\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "a key that only a merge of three brings, beside one it takes over from a pushed branch, each named once",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.StartBranch("main")
				repo.Commit("feat: a view", map[string]string{"pushed.txt": gittest.LeakedKey})
				repo.Git("push", "--quiet", "origin", gittest.Branch)
				repo.Commit("feat: a key", map[string]string{"aws.txt": gittest.LeakedKey})
				tree := repo.Git("rev-parse", "HEAD^{tree}")
				other := repo.CommitOn("main", "feat: other", map[string]string{"other.txt": "other\n"})
				leaked := repo.Git("commit-tree", tree, "-p", "main", "-p", "origin/"+gittest.Branch, "-p", other, "-m", "merge")
				repo.Git("switch", "--quiet", "main")
				repo.Git("reset", "--quiet", "--hard", leaked)
				return []string{"\n  " + leaked[:7] + " aws.txt:1  aws-access-token\n", "\n  " + leaked[:7] + " pushed.txt:1  aws-access-token\n"}
			},
			contains: []string{"failed  keys     2 leaks found\n"},
			code:     1,
		},
		{
			name:  "a pushed key that a merge takes over without a change of its own",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.StartBranch("main")
				repo.Commit("feat: a view", map[string]string{"pushed.txt": gittest.LeakedKey})
				repo.Git("push", "--quiet", "origin", gittest.Branch)
				repo.Git("switch", "--quiet", "main")
				repo.Commit("feat: other", map[string]string{"other.txt": "other\n"})
				repo.Git("merge", "--quiet", "--no-edit", gittest.Branch)
				return nil
			},
			contains: []string{"ok      keys     no leaks found\n"},
		},
		{
			name:  "a key that a parent has in a file git takes for binary, and the merge in one of text",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.StartBranch("main")
				repo.Commit("feat: other", map[string]string{"other.txt": "other\n"})
				repo.Git("switch", "--quiet", "main")
				repo.Commit("feat: binary", map[string]string{"aws.txt": gittest.LeakedKey + "\x00\n"})
				repo.Git("merge", "--quiet", "--no-commit", gittest.Branch)
				binary := repo.Git("rev-parse", "HEAD")
				repo.Commit("merge", map[string]string{"aws.txt": gittest.LeakedKey})
				return []string{"\n  " + binary[:7] + " aws.txt:1  aws-access-token\n",
					"\n  " + repo.Git("rev-parse", "HEAD")[:7] + " aws.txt:1  aws-access-token\n"}
			},
			contains: []string{"failed  keys     2 leaks found\n"},
			code:     1,
		},
		{
			name:  "a key below a line that a parent ends with",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.StartBranch("main")
				repo.Commit("feat: a name", map[string]string{"api.txt": "api_key =\n"})
				repo.Git("switch", "--quiet", "main")
				repo.Commit("feat: other", map[string]string{"other.txt": "other\n"})
				repo.Git("merge", "--quiet", "--no-commit", gittest.Branch)
				repo.Commit("merge", map[string]string{"api.txt": "api_key =\n\"q7Zk2Vx9Lm4T" + "b8Rw3Nc6Yp1Hs5Jd\""})
				return []string{"\n  " + repo.Git("rev-parse", "HEAD")[:7] + " api.txt:1  generic-api-key\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "a git that fails while the merges are picked",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: clean", map[string]string{"clean.txt": "clean\n"})
				program, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				gittest.StandIn(t, "git", `for word; do
						if test "$word" = --remerge-diff; then echo 'fatal: no merges' >&2; exit 128; fi
					done
					exec `+program+` "$@"`)
				return nil
			},
			contains: []string{"failed  keys     scan failed\n\n  fatal: no merges\n"},
			code:     1,
		},
		{
			name:  "a gitleaks that ends without a report on the merges",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				gitleaksSkipsMerges(t, repo, "clean\n")
				return nil
			},
			contains: []string{"failed  keys     scan failed\n\n  gitleaks exited with 0\n"},
			code:     1,
		},
		{
			name:  "a key beside merges that gitleaks can't read",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				gitleaksSkipsMerges(t, repo, gittest.LeakedKey)
				return []string{"\n  " + repo.Git("rev-parse", "HEAD~1")[:7] + " aws.txt:1  aws-access-token\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "a key that a merge brings to a file that was binary in a parent",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.StartBranch("main")
				repo.Commit("feat: binary", map[string]string{"aws.txt": "a\x00b\n"})
				repo.Git("switch", "--quiet", "main")
				repo.Commit("feat: text", map[string]string{"aws.txt": "text\n"})
				repo.Git("merge", "--quiet", "--no-commit", "--strategy-option=ours", gittest.Branch)
				repo.Commit("merge", map[string]string{"aws.txt": gittest.LeakedKey})
				return []string{"\n  " + repo.Git("rev-parse", "HEAD")[:7] + " aws.txt:1  aws-access-token\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "a key in a commit that git replace makes the parent of a pushed one",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				pushed := repo.CommitOn("main", "feat: recent", map[string]string{"recent.txt": "recent\n"})
				repo.Git("push", "--quiet", "origin", pushed+":refs/heads/recent")
				repo.Commit("feat: add", map[string]string{"aws.txt": gittest.LeakedKey})
				leaked := repo.Git("rev-parse", "HEAD")
				repo.Git("replace", "--graft", pushed, leaked)
				return []string{"\n  " + leaked[:7] + " aws.txt:1  aws-access-token\n", "\nhint:  git rebase -i " + leaked + "~1\n"}
			},
			contains: []string{"failed  keys     1 leak found\n"},
			code:     1,
		},
		{
			name:  "the project's settings on main and what the check sees, whatever git replace puts in their place",
			check: "echo the user has no say",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				const file = ".claude/cortex.toml"
				repo.Commit("chore: a check", map[string]string{file: "[repo]\ncheck = \"git show HEAD:README.md\"\n"})
				repo.Git("push", "--quiet", "origin", "main")
				for path, content := range map[string]string{file: "[repo]\ncheck = \"echo another check\"\n", "README.md": "replaced\n"} {
					gittest.Write(t, filepath.Join(repo.Top, "other"), content)
					repo.Git("replace", repo.Git("rev-parse", "HEAD:"+path), repo.Git("hash-object", "-w", "other"))
				}
				return nil
			},
			contains: []string{"ok      checks   git show HEAD:README.md\n\n  # weather\n"},
		},
		{
			name:  "a file called HEAD, and more merges of three and pushed branches than a command line can name",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: a file", map[string]string{"HEAD": "a file\n"})
				gittest.Run(t, repo.Top, "sh", "-c", `for i in $(seq 3300); do
					printf 'commit refs/remotes/origin/b%s\ncommitter %s %s +0000\ndata 0\nfrom refs/heads/main^0\n\n' $i "$0" $((1700000000 + i))
				done | git fast-import --quiet
				from='from refs/heads/main^0'
				for i in $(seq 3299); do
					printf 'commit refs/heads/merged\ncommitter %s 1700000000 +0000\ndata 0\n%s\n' "$0" "$from"
					printf 'merge refs/remotes/origin/b%s^0\n' $i $((i + 1))
					from=
				done | git fast-import --quiet`, gittest.Contributor)
				repo.Git("reset", "--quiet", "--hard", "merged")
				return nil
			},
			contains: []string{"ok      keys     no leaks found\n"},
		},
		{
			name:  "a warning of git's that ends nothing, in the language of the user",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: clean", map[string]string{"clean.txt": "clean\n"})
				program, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("LC_ALL", "de_DE.UTF-8")
				gittest.StandIn(t, "git", `if test "$3" = log && test "$LC_ALL" = C; then
						echo 'warning: exhaustive rename detection was skipped due to too many files.' >&2
					elif test "$3" = log; then
						echo 'Warnung: genaue Erkennung für Umbenennungen wurde aufgrund zu vieler Dateien' >&2
					fi
					exec `+program+` "$@"`)
				return nil
			},
			contains: []string{"ok      keys     no leaks found\n"},
		},
		{
			name:  "a partial clone, which fetches what the search needs",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				makePartialClone(t, repo)
				return nil
			},
			contains: []string{"ok      keys     no leaks found\n"},
		},
		{
			name:  "a partial clone whose remote is gone",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				makePartialClone(t, repo)
				repo.Git("remote", "set-url", "origin", "/gone")
				return nil
			},
			contains: []string{"failed  keys     scan failed\n\n  fatal: '/gone' does not appear to be a git repository\n"},
			code:     1,
		},
		{
			name:  "a shallow clone, whose first commit has a parent that isn't there",
			check: "true",
			commits: func(t *testing.T, repo *gittest.Repo) []string {
				repo.Commit("feat: a view", map[string]string{"view.txt": "view\n"})
				repo.Git("push", "--quiet", "origin", "main")
				repo.Git("fetch", "--quiet", "--depth=1", "origin", "main")
				repo.Git("remote", "remove", "origin")
				repo.Git("reflog", "expire", "--expire=now", "--all")
				repo.Git("gc", "--quiet", "--prune=now")
				return nil
			},
			contains: []string{"ok      keys     no leaks found\n"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gittest.Isolate(t)
			repo := gittest.New(t, "weather")
			user := "[repo]\ncheck = '''" + c.check + "'''\n"
			if c.isMemory {
				user += "[memory]\nproject = \"" + repo.Top + "/projects/{repo}\"\n"
			}
			gittest.UserSettings(t, user)
			repo.Commit("feat: start", map[string]string{"README.md": "# weather\n"})
			contains := c.contains
			if c.commits != nil {
				repo.Git("remote", "add", "origin", gittest.Bare(t))
				repo.Git("push", "--quiet", "origin", "main")
				contains = append(contains, c.commits(t, repo)...)
			}
			t.Setenv(unevaluatedVariable, recorded(t, "flake-not-evaluated.txt"))
			// cortex works from any folder of the repo
			below := filepath.Join(repo.Top, "docs")
			if err := os.Mkdir(below, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(below)
			printed := filepath.Join(t.TempDir(), "printed")
			t.Setenv(printedVariable, printed)
			out, err := os.Create(printed)
			if err != nil {
				t.Fatal(err)
			}
			p := &output.Printer{Asks: true, Out: out, Err: out, In: bufio.NewReader(strings.NewReader(""))}
			code := check.Run(p, c.arguments)
			out.Close()
			text, err := os.ReadFile(printed)
			if err != nil {
				t.Fatal(err)
			}
			got := string(text)
			if head := "weather  main\n\n"; c.arguments == nil {
				if !strings.HasPrefix(got, head) {
					t.Errorf("no %q first in\n%s", head, got)
				}
				got = strings.TrimPrefix(got, head)
			}
			if c.want != "" && got != c.want || code != c.code {
				t.Errorf("exit %d, got\n%s", code, got)
			}
			for _, part := range contains {
				if !strings.Contains(got, part) {
					t.Errorf("no %q in\n%s", part, got)
				}
			}
			if c.absent != "" && strings.Contains(got, c.absent) {
				t.Errorf("%q in\n%s", c.absent, got)
			}
		})
	}
}

func gitleaksSkipsMerges(t *testing.T, repo *gittest.Repo, content string) {
	t.Helper()
	other := repo.CommitOn("main", "feat: other", map[string]string{"other.txt": "other\n"})
	repo.Commit("feat: a file", map[string]string{"aws.txt": content})
	repo.Git("merge", "--quiet", "--no-commit", other)
	repo.Commit("merge", map[string]string{"other.txt": "another\n"})
	program, err := exec.LookPath("gitleaks")
	if err != nil {
		t.Fatal(err)
	}
	gittest.StandIn(t, "gitleaks", `case "$*" in *--no-merges*) exec `+program+` "$@" ;; esac`)
}

// No commit has a key, since its row would hide that another wasn't read.
func makePartialClone(t *testing.T, repo *gittest.Repo) {
	t.Helper()
	const file, other = "README.md", "other.txt"
	var objects []string
	replaced := func(file string) { objects = append(objects, repo.Git("rev-parse", "HEAD:"+file)) }
	replaced(file)
	repo.Commit("feat: other", map[string]string{other: "other\n"})
	replaced(other)
	repo.StartBranch("main")
	repo.Commit("feat: five", map[string]string{file: "five\n"})
	replaced(file)
	repo.Git("switch", "--quiet", "main")
	repo.Commit("feat: six", map[string]string{file: "six\n"})
	repo.Git("push", "--quiet", "origin", gittest.Branch, "main:refs/heads/six")
	replaced(file)
	repo.Git("merge", "--quiet", "--no-commit", "--strategy-option=ours", gittest.Branch)
	repo.Commit("merge", map[string]string{file: "five and six\n"})
	replaced(file)
	changed := repo.CommitOn("main~1", "feat: another", map[string]string{other: "another\n"})
	added := repo.CommitOn("main~1", "feat: a third", map[string]string{"third.txt": "third\n"})
	repo.Git("push", "--quiet", "origin", changed+":refs/heads/changed", added+":refs/heads/added")
	repo.Git("merge", "--quiet", "--no-edit", changed, added)
	repo.Commit("feat: seven", map[string]string{file: "seven\n"})
	replaced(file)
	// the remote has the files, but the merges don't count as pushed
	repo.Git("push", "--quiet", "origin", "main:refs/heads/kept")
	repo.Git("update-ref", "-d", "refs/remotes/origin/kept")
	repo.Commit("feat: eight", map[string]string{file: "eight\n", "HEAD": "a file\n"})
	repo.Git("config", "remote.origin.promisor", "true")
	// as in a clone with --filter=blob:none that never had them checked out
	for _, object := range objects {
		if err := os.Remove(filepath.Join(repo.Top, ".git", "objects", object[:2], object[2:])); err != nil {
			t.Fatal(err)
		}
	}
}

func recorded(t *testing.T, name string) string {
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}
