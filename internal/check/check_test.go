// Test of cortex check: the Nix checks that pass counted and each failed one named, another command's output as it
// is, and keys in commits not pushed.
package check_test

import (
	"bufio"
	"os"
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
		// commits makes the repo's history beyond its first commit, and returns more of what the output contains.
		commits  func(repo *gittest.Repo) []string
		want     string
		contains []string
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
			name:      "an argument it doesn't know",
			check:     "echo 'overdue: the review of forecast-view'",
			arguments: []string{"--nonsense"},
			want:      "error: check takes no arguments\nusage: cortex check\n",
			code:      2,
		},
		{
			name:  "a key in a commit that isn't pushed, deleted since",
			check: "true",
			commits: func(repo *gittest.Repo) []string {
				repo.Git("remote", "add", "origin", gittest.Bare(t))
				repo.Git("push", "--quiet", "origin", "main")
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
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gittest.Isolate(t)
			gittest.UserSettings(t, "[repo]\ncheck = '''"+c.check+"'''\n")
			repo := gittest.New(t, "weather")
			repo.Commit("feat: start", map[string]string{"README.md": "# weather\n"})
			contains := c.contains
			if c.commits != nil {
				contains = append(contains, c.commits(repo)...)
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
