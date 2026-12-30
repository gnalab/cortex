// Test of cortex check: the Nix checks that pass counted and each failed one named, another command's output as it
// is, and keys in commits not pushed.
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

// printedVariable names the file the output goes to, so that a check can show what was printed before it ran.
const printedVariable = "PRINTED"

// unevaluatedVariable names the recorded output of a flake Nix couldn't evaluate, so that the command in its row is as
// wide wherever the tests run.
const unevaluatedVariable = "UNEVALUATED"

func TestCheck(t *testing.T) {
	cases := []struct {
		name      string
		check     string
		arguments []string
		// memory says that the repo holds the memories of all projects.
		memory bool
		// commits makes the repo's history beyond its first commit, which is pushed, and returns more of what the output
		// contains.
		commits  func(t *testing.T, repo *gittest.Repo) []string
		want     string
		contains []string
		// absent is a part the output must not hold.
		absent string
		code   int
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
			name:      "an argument it doesn't know",
			check:     "echo 'overdue: the review of forecast-view'",
			arguments: []string{"--nonsense"},
			want:      "error: check takes no arguments\nusage: cortex check\n",
			code:      2,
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
			name:   "a key in a memory with a repo of its own, beside one that is pushed",
			check:  "true",
			memory: true,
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
				gittest.StandIn(t, "gitleaks", scanner+" \"$@\"\ncode=$?\ngit push --quiet origin main\nexit $code")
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
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gittest.Isolate(t)
			repo := gittest.New(t, "weather")
			user := "[repo]\ncheck = '''" + c.check + "'''\n"
			if c.memory {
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
			t.Chdir(repo.Top)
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
			// the head comes first, then the rows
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

func recorded(t *testing.T, name string) string {
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}
