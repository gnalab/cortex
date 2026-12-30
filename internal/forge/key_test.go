// Test of the key from git: which one it is, where it goes, and that nobody is asked for it.
package forge_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cortex/internal/forge"
	"cortex/internal/forgetest"
	"cortex/internal/git"
	"cortex/internal/gittest"
)

func TestKeyFromGit(t *testing.T) {
	gittest.Isolate(t)
	scene := gittest.New(t, "weather")
	repo, err := git.Open(scene.Top)
	if err != nil {
		t.Fatal(err)
	}
	user, password, sent := "", "", false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, sent = r.BasicAuth()
		w.Write([]byte("[]"))
	}))
	defer server.Close()
	forgetest.SetAPI(t, "codeberg.org", server.URL)

	folder := t.TempDir()
	asked, prompted := filepath.Join(folder, "asked"), filepath.Join(folder, "prompted")
	askpass := filepath.Join(folder, "askpass")
	gittest.Script(t, askpass, "echo \"$1\" >> "+prompted+"\necho typed")
	t.Setenv("SSH_ASKPASS", askpass)
	scene.Git("config", "--global", "core.askPass", askpass)
	const ssh, https = "git@codeberg.org:me/weather.git", "https://codeberg.org/me/weather.git"
	const answers = "echo username=me; echo password=a-key"
	for _, c := range []struct {
		name, address, helper string
		// what the helper is asked, if it matters
		asked, user, password string
	}{
		{"SSH", ssh, answers, "protocol=https\nhost=codeberg.org\npath=me/weather.git\n", "me", "a-key"},
		{"HTTPS", https, answers, "protocol=https\nhost=codeberg.org\npath=me/weather.git\n", "me", "a-key"},
		{"HTTP, which would show the key", "http://codeberg.org/me/weather", answers, "protocol=https\nhost=codeberg.org\npath=me/weather.git\n", "me", "a-key"},
		{"a line break in the path", "git@codeberg.org:me/weather\nhost=evil.example", answers, "", "", ""},
		{"two accounts", "https://work@codeberg.org/me/weather.git", "if grep -q username=work " + asked + "; then echo password=of-work; else " + answers + "; fi",
			"protocol=https\nhost=codeberg.org\npath=me/weather.git\nusername=work\n", "work", "of-work"},
		{"a key in the address", "https://me:in%20it@codeberg.org/me/weather.git", "false", "", "me", "in it"},
		{"no helper has one", ssh, "true", "", "", ""},
		{"half an answer", ssh, "echo username=me", "", "", ""},
		{"an expired one", ssh, answers + "; echo password_expiry_utc=1", "", "", ""},
		{"of a kind that wasn't asked for", ssh, "echo capability[]=authtype; echo authtype=Bearer; echo credential=x", "", "", ""},
		{"a helper that would ask", ssh, `test "$GCM_INTERACTIVE$GIT_TERMINAL_PROMPT$(git config credential.interactive)" = never0false && ` + answers, "", "me", "a-key"},
		{"a helper that hangs", ssh, "sleep 30 & sleep 30", "", "", ""},
	} {
		os.Remove(asked)
		scene.Git("config", "--global", "credential.useHttpPath", "true")
		scene.Git("config", "--global", "credential.helper", `!f() { test "$1" = get || exit; cat > `+asked+"; "+c.helper+"; }; f")
		user, password, sent = "", "", false
		started := time.Now()
		at := forge.Locate("", c.address)
		key, found := forge.KeyFromGit(repo, at, c.address)
		if found {
			if _, err := forge.NewAPI(at, key).OpenPulls("main", "me/weather", "forecast-view"); err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		was, _ := os.ReadFile(asked)
		if user != c.user || password != c.password || sent != (c.password != "") || c.asked != "" && string(was) != c.asked {
			t.Errorf("%s: sent %q and %q, git was asked for\n%s", c.name, user, password, was)
		}
		if took := time.Since(started); took > 20*time.Second {
			t.Errorf("%s took %v", c.name, took)
		}
	}
	if text, err := os.ReadFile(prompted); err == nil {
		t.Errorf("somebody was asked:\n%s", text)
	}
}
