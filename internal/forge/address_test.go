// Test of what an address says: the forge, the repo's name there, and the page where a pull request is opened.
package forge_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"cortex/internal/forge"
	"cortex/internal/gittest"
)

func TestLocate(t *testing.T) {
	const branch = "feat/forecast-view"
	asked := filepath.Join(t.TempDir(), "asked")
	t.Setenv("ASKED", asked)
	gittest.StandIn(t, "ssh", `test "$1 $2" = "-G --" && test $# = 3 || exit 1
echo "$3" >> "$ASKED"
echo "user me"
case $3 in
GitHub-work) echo "hostname ssh.github.com" ;;
own) echo "hostname Git.example.org" ;;
hangs) sleep 20 & sleep 20 ;;
-*) exit 255 ;;
*) echo "hostname $3" ;;
esac`)
	const own = "https://me:a-password@git.example.org:8443/forge/"
	for _, c := range []struct {
		address, forgeURL string
		// the page is empty for an unknown forge
		host, fullName, page string
		atForgeURL, asksSSH  bool
	}{
		{address: "git@github.com:me/weather.git", host: "github.com", fullName: "me/weather", page: "https://github.com/me/weather/compare/main...feat/forecast-view?expand=1"},
		{address: "https://me:a-password@GitHub.com/me/weather/", host: "github.com", fullName: "me/weather", page: "https://github.com/me/weather/compare/main...feat/forecast-view?expand=1"},
		{address: "ssh://git@ssh.github.com:443/me/weather.git", host: "github.com", fullName: "me/weather", page: "https://github.com/me/weather/compare/main...feat/forecast-view?expand=1"},
		{address: "work@GitHub-work:me/weather.git", host: "github.com", fullName: "me/weather", page: "https://github.com/me/weather/compare/main...feat/forecast-view?expand=1", asksSSH: true},
		{address: "https://github.com/me/weather/extra", host: "github.com", fullName: "me/weather/extra"},
		{address: "git@github.com:weather", host: "github.com", fullName: "weather"},
		{address: "https://github.com.example.org/me/weather", host: "github.com.example.org", fullName: "me/weather"},
		{address: "https://codeberg.org/me/weather.git", host: "codeberg.org", fullName: "me/weather", page: "https://codeberg.org/me/weather/compare/main...feat/forecast-view"},
		{address: "ssh://git@codeberg.org/pages/me/weather", host: "codeberg.org", fullName: "pages/me/weather"},
		{address: "git@gitlab.com:me/weather.git", host: "gitlab.com", fullName: "me/weather",
			page: "https://gitlab.com/me/weather/-/merge_requests/new?merge_request%5Bsource_branch%5D=feat%2Fforecast-view"},
		{address: "ssh://git@altssh.gitlab.com:443/group/sub/weather.git", host: "gitlab.com", fullName: "group/sub/weather",
			page: "https://gitlab.com/group/sub/weather/-/merge_requests/new?merge_request%5Bsource_branch%5D=feat%2Fforecast-view"},

		{address: "ssh://git@git.example.org:2222/me/weather.git", forgeURL: own, host: "git.example.org", fullName: "me/weather",
			page: "https://git.example.org:8443/forge/me/weather/compare/main...feat/forecast-view", atForgeURL: true},
		{address: "https://GIT.example.org/forge/me/weather.git", forgeURL: own, host: "git.example.org", fullName: "me/weather",
			page: "https://git.example.org:8443/forge/me/weather/compare/main...feat/forecast-view", atForgeURL: true},
		{address: "git@own:me/weather.git", forgeURL: own, host: "git.example.org", fullName: "me/weather",
			page: "https://git.example.org:8443/forge/me/weather/compare/main...feat/forecast-view", atForgeURL: true, asksSSH: true},
		{address: "git@git.example.org:weather.git", forgeURL: own, host: "git.example.org", fullName: "weather"},
		{address: "git@github.com:me/weather.git", forgeURL: "https://github.com", host: "github.com", fullName: "me/weather",
			page: "https://github.com/me/weather/compare/main...feat/forecast-view?expand=1", atForgeURL: true},
		{address: "git@codeberg.org:me/weather.git", forgeURL: "https://codeberg.org/", host: "codeberg.org", fullName: "me/weather",
			page: "https://codeberg.org/me/weather/compare/main...feat/forecast-view", atForgeURL: true},
		{address: "git@codeberg.org:me/weather.git", forgeURL: own, host: "codeberg.org", fullName: "me/weather",
			page: "https://codeberg.org/me/weather/compare/main...feat/forecast-view"},

		{address: "git@git.example.org:group/sub/weather.git", host: "git.example.org", fullName: "group/sub/weather", asksSSH: true},
		{address: "https://own/me/weather.git", host: "own", fullName: "me/weather"},
		{address: "git@-oProxyCommand=x:me/weather.git", host: "-oproxycommand=x", fullName: "me/weather", asksSSH: true},
		{address: "/srv/git/me/weather.git", fullName: "srv/git/me/weather"},
		{address: "file:///srv/git/me/weather.git", fullName: "srv/git/me/weather"},
	} {
		os.Remove(asked)
		at := forge.Locate(c.forgeURL, c.address)
		_, err := os.Stat(asked)
		if at.Host != c.host || at.FullName != c.fullName || at.RequestPage("main", branch) != c.page || at.AtForgeURL != c.atForgeURL || (err == nil) != c.asksSSH {
			t.Errorf("%s with forge.url %q: %+v, page %q, ssh asked: %v", c.address, c.forgeURL, at, at.RequestPage("main", branch), err == nil)
		}
	}

	started := time.Now()
	if at := forge.Locate("", "git@hangs:me/weather.git"); at.Host != "hangs" || time.Since(started) > 15*time.Second {
		t.Errorf("an ssh that hangs: %+v after %v", at, time.Since(started))
	}
	t.Setenv("PATH", t.TempDir())
	if at := forge.Locate("", "git@GitHub-work:me/weather.git"); at.Host != "github-work" {
		t.Errorf("without ssh: %+v", at)
	}
}

func TestRequestPage(t *testing.T) {
	const own = "https://git.example.org"
	const target, branch = "release/#1", `fix/50%-"a"&ü`
	for address, want := range map[string]string{
		"https://github.com/me/weather":   "https://github.com/me/weather/compare/release/%231...fix/50%25-%22a%22&%C3%BC?expand=1",
		"https://codeberg.org/me/weather": "https://codeberg.org/me/weather/compare/release/%231...fix/50%25-%22a%22&%C3%BC",
		own + "/me/weather":               own + "/me/weather/compare/release/%231...fix/50%25-%22a%22&%C3%BC",
		"https://gitlab.com/me/weather":   "https://gitlab.com/me/weather/-/merge_requests/new?merge_request%5Bsource_branch%5D=fix%2F50%25-%22a%22%26%C3%BC",
		"https://forge.example.org/me/w":  "",
	} {
		if page := forge.Locate(own, address).RequestPage(target, branch); page != want {
			t.Errorf("%s: %s, want %s", address, page, want)
		}
	}
}
