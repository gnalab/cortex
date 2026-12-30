// A local bare repo that git reaches over SSH at any host.
package forgetest

import (
	"fmt"
	"path/filepath"
	"testing"

	"cortex/internal/gittest"
)

// the address, which works until the next call
func SSH(t *testing.T, host, fullName, remote string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "ssh")
	// the last argument is the program on the other side and the quoted path it gets
	content := fmt.Sprintf("for line; do :; done\neval \"set -- $line\"\n"+
		"test \"$2\" = %q || exit 1\nexec git \"${1#git-}\" %q", fullName+".git", remote)
	gittest.Script(t, script, content)
	t.Setenv("GIT_SSH_COMMAND", script)
	t.Setenv("GIT_SSH_VARIANT", "simple")
	return "git@" + host + ":" + fullName + ".git"
}
