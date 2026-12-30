// Test of the output's form, without color and with it.
package output

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"cortex/internal/process"
)

type exists struct{ name string }

func (e exists) Error() string  { return e.name + " is a repository already" }
func (e exists) WayOut() string { return "open it with: cortex open " + e.name }

// \x1b]8;;\x1b\\ is the end of a link that nothing opened
const stranger = `diff --git a/gone.txt b/gone.txt
deleted file mode 100644
index b023018..0000000
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
diff --git a/logo.png b/logo.png
new file mode 100644
index 0000000..96c539b
Binary files /dev/null and b/logo.png differ
diff --git a/old-name.txt b/new-name.txt
similarity index 82%
rename from old-name.txt
rename to new-name.txt
index b566061..2019eda 100644
--- a/old-name.txt
+++ b/new-name.txt
@@ -4,3 +4,4 @@ three
 four
 five
 six
+seven
diff --git a/notes.txt b/notes.txt
new file mode 100644
index 0000000..86f9002
--- /dev/null
+++ b/notes.txt
@@ -0,0 +1,4 @@
+` + "\x1b[31mred\x1b[0m" + `
+` + "admin\u202e = true" + `
+` + "echo hi\x1b]8;;\x1b\\ there" + `
+` + "a\u200bb\u00adc\ufeffd\U000e0041e\ufe0ff\U000e0100g\u115fh\u1160i\u3164j\uffa0k\u2028l\u2029m\u034fn\u180bo\u180ep\u180fq\u2800r" + `
diff --git a/run.sh b/run.sh
old mode 100644
new mode 100755
`

const moved = "error: main moved on\n" +
	"hint:  git -C '/home/name/my projects' \\\n       merge origin/main && git -C ~/b \\\n       status\n"

func TestOutput(t *testing.T) {
	cases := []struct {
		name   string
		answer string
		piped  bool
		width  int
		print  func(p *Printer, wait func(time.Duration))
		// colorErr is the same as err if it is empty
		plain, color, err, colorErr string
		code                        int
	}{
		{
			name:  "the owner's example of a review: the time at the end of its row, the issues listed, the second column cut, also in a wider terminal",
			width: 200,
			print: func(p *Printer, wait func(time.Duration)) {
				p.Head("weather", "v0.1.0 .. main, 6 commits")
				step := p.Start("review", "medium")
				wait(112 * time.Second)
				step.Failed("2 issues")
				p.Pairs([][2]string{{"src/client.go:88", "the time limit is never applied"},
					{"src/view.go:31", "crashes when the forecast is empty, and also when it has more days than the view " +
						"has room for"}})
				p.Text("Details in .claude/exchange/review-findings.md")
			},
			plain: `weather  v0.1.0 .. main, 6 commits

failed  review   2 issues                       1 min 52 s

  src/client.go:88   the time limit is never applied
  src/view.go:31     crashes when the forecast is empty, and also when it has more days than the...

Details in .claude/exchange/review-findings.md
`,
			color: "\x1b[1mweather\x1b[0m  v0.1.0 .. main, 6 commits\n" +
				"\n" +
				"\x1b[33m...\x1b[0m     review   medium                                0 s\r\x1b[2K" +
				"\x1b[31mfailed\x1b[0m  review   2 issues                       1 min 52 s\n" +
				"\n" +
				"  src/client.go:88   the time limit is never applied\n" +
				"  src/view.go:31     crashes when the forecast is empty, and also when it has more days than the...\n" +
				"\n" +
				"Details in .claude/exchange/review-findings.md\n",
			code: 1,
		},
		{
			name:   "a yes goes on",
			answer: "y\n",
			print: func(p *Printer, wait func(time.Duration)) {
				p.Head("weather", "feat/forecast-view -> main, 1 commit")
				step := p.Start("checks", "")
				wait(12 * time.Second)
				step.Ok("7 passed")
				if p.Ask("Open a pull request into main") {
					p.Ok("push", "feat/forecast-view, signed")
				}
			},
			plain: `weather  feat/forecast-view -> main, 1 commit

ok      checks   7 passed                             12 s

Open a pull request into main? [y/N] 
ok      push     feat/forecast-view, signed
`,
			color: "\x1b[1mweather\x1b[0m  feat/forecast-view -> main, 1 commit\n" +
				"\n" +
				"\x1b[33m...\x1b[0m     checks                                         0 s\r\x1b[2K" +
				"\x1b[32mok\x1b[0m      checks   7 passed                             12 s\n" +
				"\n" +
				// the owner's Enter ends the question's line, so one line end makes the empty line
				"\x1b[34mOpen a pull request into main? [y/N]\x1b[0m \n" +
				"\x1b[32mok\x1b[0m      push     feat/forecast-view, signed\n",
		},
		{
			name: "a failed check named below its row, a program's output, a link",
			print: func(p *Printer, wait func(time.Duration)) {
				p.Head("weather", "main")
				step := p.Start("checks", "")
				wait(12 * time.Second)
				step.Failed("1 failed, 6 passed")
				p.Line("version")
				p.Detail(`VERSION: "0.1" is not a version X.Y.Z`)
				// a program that printed nothing, or only line ends, adds no line
				p.Raw("")
				p.Raw("\r\n\n")
				p.Ok("keys", "no leaks found")
				p.Skipped("review", "review.command not set")
				p.Raw("\n\nremote error\r\nConnection closed.\r\n")
				p.Ok("push", p.Link("pull request #1", "https://forge.example.org/owner/weather/pulls/1"))
			},
			plain: `weather  main

failed  checks   1 failed, 6 passed                   12 s

  version
    VERSION: "0.1" is not a version X.Y.Z

ok      keys     no leaks found
skipped review   review.command not set

  remote error
  Connection closed.

ok      push     pull request #1, https://forge.example.org/owner/weather/pulls/1
`,
			color: "\x1b[1mweather\x1b[0m  main\n" +
				"\n" +
				"\x1b[33m...\x1b[0m     checks                                         0 s\r\x1b[2K" +
				"\x1b[31mfailed\x1b[0m  checks   1 failed, 6 passed                   12 s\n" +
				"\n" +
				"  version\n" +
				"    \x1b[2mVERSION: \"0.1\" is not a version X.Y.Z\x1b[0m\n" +
				"\n" +
				"\x1b[32mok\x1b[0m      keys     no leaks found\n" +
				"skipped review   review.command not set\n" +
				"\n" +
				"  \x1b[2mremote error\x1b[0m\n" +
				"  \x1b[2mConnection closed.\x1b[0m\n" +
				"\n" +
				"\x1b[32mok\x1b[0m      push     \x1b]8;;https://forge.example.org/owner/weather/pulls/1\x1b\\pull request #1\x1b]8;;\x1b\\\n",
			code: 1,
		},
		{
			name: "a stranger's change hides nothing: each file at the start of the line, and what it found returned",
			print: func(p *Printer, wait func(time.Duration)) {
				changed := p.Diff(stranger, func(path string, created bool) (string, string) {
					if !created {
						return "", ""
					}
					return "binary, 16 bytes, new, not executable", "git show 1a2b3c4:" + path + " | cat -v"
				})
				for _, file := range changed {
					p.Warning(fmt.Sprintf("%s, executable %v, hidden on %v", file.Path, file.BecomesExecutable, file.HiddenLines))
				}
			},
			plain: `gone.txt  +0 -1, deleted, mode 100644
@@ -1 +0,0 @@
-bye

logo.png  binary, 16 bytes, new, not executable
  git show 1a2b3c4:logo.png | cat -v

new-name.txt  +1 -0, renamed from old-name.txt
@@ -4,3 +4,4 @@ three
 four
 five
 six
+seven

notes.txt  +4 -0, new, mode 100644
@@ -0,0 +1,4 @@
+\x1b[31mred\x1b[0m
+admin\u202e = true
+echo hi\x1b]8;;\x1b\ there
+a\u200bb\u00adc\ufeffd\U000e0041e\ufe0ff\U000e0100g\u115fh\u1160i\u3164j\uffa0k\u2028l\u2029m\u034f
+n\u180bo\u180ep\u180fq\u2800r

run.sh  +0 -0, mode 100644 -> 100755
`,
			color: "gone.txt  +0 -1, deleted, mode 100644\n" +
				"\x1b[2m@@ -1 +0,0 @@\x1b[0m\n" +
				"\x1b[31m-bye\x1b[0m\n" +
				"\n" +
				"logo.png  binary, 16 bytes, new, not executable\n" +
				"  \x1b[2mgit show 1a2b3c4:logo.png | cat -v\x1b[0m\n" +
				"\n" +
				"new-name.txt  +1 -0, renamed from old-name.txt\n" +
				"\x1b[2m@@ -4,3 +4,4 @@ three\x1b[0m\n" +
				" four\n" +
				" five\n" +
				" six\n" +
				"\x1b[32m+seven\x1b[0m\n" +
				"\n" +
				"notes.txt  +4 -0, new, mode 100644\n" +
				"\x1b[2m@@ -0,0 +1,4 @@\x1b[0m\n" +
				"\x1b[32m+\\x1b[31mred\\x1b[0m\x1b[0m\n" +
				"\x1b[32m+admin\\u202e = true\x1b[0m\n" +
				"\x1b[32m+echo hi\\x1b]8;;\\x1b\\ there\x1b[0m\n" +
				"\x1b[32m+a\\u200bb\\u00adc\\ufeffd\\U000e0041e\\ufe0ff\\U000e0100g\\u115fh\\u1160i\\u3164j\\uffa0k\\u2028l\\u2029m\\u034f\x1b[0m\n" +
				"\x1b[32m+n\\u180bo\\u180ep\\u180fq\\u2800r\x1b[0m\n" +
				"\n" +
				"run.sh  +0 -0, mode 100644 -> 100755\n",
			err: "\nwarning: gone.txt, executable false, hidden on []\n" +
				"warning: logo.png, executable false, hidden on []\n" +
				"warning: new-name.txt, executable false, hidden on []\n" +
				"warning: notes.txt, executable false, hidden on [1 2 3 4]\n" +
				"warning: run.sh, executable true, hidden on []\n",
			colorErr: "\n\x1b[33mwarning:\x1b[0m gone.txt, executable false, hidden on []\n" +
				"\x1b[33mwarning:\x1b[0m logo.png, executable false, hidden on []\n" +
				"\x1b[33mwarning:\x1b[0m new-name.txt, executable false, hidden on []\n" +
				"\x1b[33mwarning:\x1b[0m notes.txt, executable false, hidden on [1 2 3 4]\n" +
				"\x1b[33mwarning:\x1b[0m run.sh, executable true, hidden on []\n",
		},
		{
			name: "no answer is no: aborted, with exit 1",
			print: func(p *Printer, wait func(time.Duration)) {
				if p.Ask("Push to origin/main") {
					p.Ok("push", "origin/main")
				}
			},
			plain: "Push to origin/main? [y/N] \nAborted.\n",
			color: "\x1b[34mPush to origin/main? [y/N]\x1b[0m \nAborted.\n",
			code:  1,
		},
		{
			name:   "Enter is no, and so is anything but y and yes",
			answer: "\nyep\nYES\n",
			print: func(p *Printer, wait func(time.Duration)) {
				for _, action := range []string{"Open", "Update", "Push"} {
					if p.Ask(action) {
						p.Ok("push", action)
					}
				}
			},
			plain: "Open? [y/N] Aborted.\n\nUpdate? [y/N] Aborted.\n\nPush? [y/N] \nok      push     Push\n",
			color: "\x1b[34mOpen? [y/N]\x1b[0m Aborted.\n\n\x1b[34mUpdate? [y/N]\x1b[0m Aborted.\n\n\x1b[34mPush? [y/N]\x1b[0m \n" +
				"\x1b[32mok\x1b[0m      push     Push\n",
			code: 1,
		},
		{
			name:   "a y through a pipe is no: the question is shown, not asked",
			answer: "y\n",
			piped:  true,
			print: func(p *Printer, wait func(time.Duration)) {
				if p.Ask("Push to origin/main") {
					p.Ok("push", "origin/main")
				}
			},
			plain: "Push to origin/main? [y/N] \nAborted.\n",
			color: "\x1b[34mPush to origin/main? [y/N]\x1b[0m \nAborted.\n",
			code:  1,
		},
		{
			name: "an error with its hint, a failed command with its output, a usage and a warning; the usage decides the exit",
			print: func(p *Printer, wait func(time.Duration)) {
				p.Error(exists{"weather"})
				p.Error(&process.Error{Command: "git fetch --quiet origin", Code: 128,
					Stderr: "fatal: '/nonexistent/origin.git' does not appear to be a git repository\r\n" +
						"fatal: Could not read from remote repository.\n\nPlease make sure\r50\t%\x07\xe9"})
				p.Error(UsageError("check takes no arguments", "cortex check"))
				p.Warning("signing failed, the commits go out unsigned", "error: no such key")
			},
			err: "error: weather is a repository already\nhint:  open it with: cortex open weather\n" +
				"error: git fetch --quiet origin exited with 128\n" +
				"  fatal: '/nonexistent/origin.git' does not appear to be a git repository\n" +
				"  fatal: Could not read from remote repository.\n" +
				"\n" +
				"  Please make sure\n" +
				"  50\t%\\x07\\xe9\n" +
				"error: check takes no arguments\nusage: cortex check\n" +
				"warning: signing failed, the commits go out unsigned\n  error: no such key\n",
			colorErr: "\x1b[31merror:\x1b[0m weather is a repository already\nhint:  open it with: cortex open weather\n" +
				"\x1b[31merror:\x1b[0m git fetch --quiet origin exited with 128\n" +
				"  fatal: '/nonexistent/origin.git' does not appear to be a git repository\n" +
				"  fatal: Could not read from remote repository.\n" +
				"\n" +
				"  Please make sure\n" +
				"  50\t%\\x07\\xe9\n" +
				"\x1b[31merror:\x1b[0m check takes no arguments\nusage: cortex check\n" +
				"\x1b[33mwarning:\x1b[0m signing failed, the commits go out unsigned\n  error: no such key\n",
			code: 2,
		},
		{
			name:  "no line wider than the terminal: a row, a line and an error wrap with their indentation, and a command goes on after a backslash, whole words and all",
			width: 40,
			print: func(p *Printer, wait func(time.Duration)) {
				step := p.Start("checks", "")
				wait(12 * time.Second)
				step.Failed("1 failed, 6 passed")
				p.Ok("push", "pull request #7 of the branch review/2026-12-28")
				p.OkAt("pr", "https://forge.example.org/owner/weather/pulls/\x1b1, unchanged")
				p.SkippedAt("pr", "open it at https://forge.example.org/owner/weather/compare/review/2026-12-28", "forge.url isn't set, so nothing opens it")
				p.Line("12 files changed, 240 insertions, 31 deletions")
				p.Raw("0123456789012345678901234567890123456789abc")
				p.Command(`git commit --quiet -m 'it'\''s five days' --author "A  Name" /home/name/weather`)
				p.Command(`echo 'a quoted word that is wider than this whole line' && true`)
				p.Command(`cat a\ file\ with\ some\ more\ spaces another\ one\\ last`)
				p.Error(Problem("forecast-view conflicts with main in src/view.go", "rebase the branch, then run cortex pr again"))
				p.Error(CommandProblem("main moved on", "git -C '/home/name/my projects' merge origin/main && git -C /home/name/b status"))
			},
			plain: `failed  checks   1 failed, 6
                 passed             12 s
ok      push     pull request #7 of the
                 branch
                 review/2026-12-28
ok      pr       https://forge.example.org/owner/weather/pulls/\x1b1, unchanged
skipped pr       open it at https://forge.example.org/owner/weather/compare/review/2026-12-28
                 forge.url isn't set, so
                 nothing opens it

  12 files changed, 240 insertions, 31
  deletions

  01234567890123456789012345678901234567
  89abc

  git commit --quiet -m \
  'it'\''s five days' --author \
  "A  Name" ~/weather
  echo \
  'a quoted word that is wider than this whole line' \
  && true
  cat \
  a\ file\ with\ some\ more\ spaces \
  another\ one\\ last
`,
			color: "\x1b[33m...\x1b[0m     checks                       0 s\r\x1b[2K" +
				"\x1b[31mfailed\x1b[0m  checks   1 failed, 6\n" +
				"                 passed             12 s\n" +
				"\x1b[32mok\x1b[0m      push     pull request #7 of the\n" +
				"                 branch\n" +
				"                 review/2026-12-28\n" +
				"\x1b[32mok\x1b[0m      pr       https://forge.example.org/owner/weather/pulls/\\x1b1, unchanged\n" +
				"skipped pr       open it at https://forge.example.org/owner/weather/compare/review/2026-12-28\n" +
				"                 forge.url isn't set, so\n" +
				"                 nothing opens it\n" +
				"\n" +
				"  12 files changed, 240 insertions, 31\n" +
				"  deletions\n" +
				"\n" +
				"  \x1b[2m01234567890123456789012345678901234567\x1b[0m\n" +
				"  \x1b[2m89abc\x1b[0m\n" +
				"\n" +
				"  git commit --quiet -m \\\n" +
				"  'it'\\''s five days' --author \\\n" +
				"  \"A  Name\" ~/weather\n" +
				"  echo \\\n" +
				"  'a quoted word that is wider than this whole line' \\\n" +
				"  && true\n" +
				"  cat \\\n" +
				"  a\\ file\\ with\\ some\\ more\\ spaces \\\n" +
				"  another\\ one\\\\ last\n",
			err: "\nerror: forecast-view conflicts with main\n       in src/view.go\n" +
				"hint:  rebase the branch, then run\n       cortex pr again\n" + moved,
			colorErr: "\n\x1b[31merror:\x1b[0m forecast-view conflicts with main\n       in src/view.go\n" +
				"hint:  rebase the branch, then run\n       cortex pr again\n" + strings.Replace(moved, "error:", "\x1b[31merror:\x1b[0m", 1),
			code: 1,
		},
	}
	for _, c := range cases {
		for _, terminal := range []bool{false, true} {
			t.Run(c.name, func(t *testing.T) {
				var out, errors bytes.Buffer
				now := time.Date(2026, 12, 27, 14, 5, 0, 0, time.UTC)
				p := &Printer{Out: &out, Err: &errors, In: bufio.NewReader(strings.NewReader(c.answer)),
					Terminal: terminal, Width: c.width, Home: "/home/name", Asks: !c.piped, clock: func() time.Time { return now }}
				c.print(p, func(span time.Duration) { now = now.Add(span) })
				want, wantErr := c.plain, c.err
				if terminal {
					want = c.color
					if c.colorErr != "" {
						wantErr = c.colorErr
					}
				}
				if out.String() != want || errors.String() != wantErr || p.Code() != c.code {
					t.Errorf("with color %v, got\n%s\n%q\n%q\n(exit %d)", terminal, out.String(), out.String(), errors.String(), p.Code())
				}
			})
		}
	}
	t.Run("a running step counts its seconds", func(t *testing.T) {
		var out bytes.Buffer
		now := time.Date(2026, 12, 27, 14, 5, 0, 0, time.UTC)
		p := &Printer{Out: &out, Terminal: true, clock: func() time.Time { return now }}
		step := p.Start("checks", "")
		p.mutex.Lock()
		now = now.Add(8 * time.Second)
		p.mutex.Unlock()
		shown := func() string {
			p.mutex.Lock()
			defer p.mutex.Unlock()
			return out.String()
		}
		for start := time.Now(); !strings.HasSuffix(shown(), " 8 s"); time.Sleep(tick / 10) {
			if time.Since(start) > 10*tick {
				t.Fatalf("got %q", shown())
			}
		}
		step.End()
	})
}
