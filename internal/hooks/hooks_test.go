// What the tests of the hooks share.
package hooks_test

import (
	"os"
	"os/exec"
	"testing"

	"cortex/internal/gittest"
	"cortex/internal/hooks"
	"cortex/internal/output"
)

// git runs this test binary as the hook: "<binary> hook <event>".
func TestMain(m *testing.M) {
	gittest.Main(m, "hook", func(p *output.Printer, arguments []string) int {
		if len(arguments) == 0 {
			return 2
		}
		return hooks.Run(p, arguments[0], arguments[1:])
	})
}

var (
	mistakenFile   = map[string]string{".claude/cortex.toml": "[repo]\nformats = \"true\"\n[commit]\nplain = false\n"}
	mistakeWarning = "warning: .claude/cortex.toml:2 on origin/main: repo.formats is not a setting\n  the project's settings don't count\n"
)

func gitWithHooks(t *testing.T, folder string, arguments ...string) (string, bool) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var options []string
	for _, event := range hooks.Events() {
		options = append(options,
			"-c", "hook.cortex-"+event+".command="+binary+" hook "+event,
			"-c", "hook.cortex-"+event+".event="+event)
	}
	command := exec.Command("git", append(options, arguments...)...)
	command.Dir = folder
	text, err := command.CombinedOutput()
	return string(text), err == nil
}

func setup(t *testing.T, settings string) *gittest.Repo {
	t.Helper()
	gittest.Isolate(t)
	if settings != "" {
		gittest.UserSettings(t, settings)
	}
	repo := gittest.New(t, "weather")
	repo.Commit("feat: start", map[string]string{"README.md": "# weather\n"})
	return repo
}
