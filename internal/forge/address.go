// Where a repo lies: the forge and the repo's name there, read from its address as git has it, a URL or host:path for SSH.
package forge

import (
	"net/url"
	"strings"
	"time"

	"cortex/internal/process"
)

type kind int

const (
	unknown kind = iota
	forgejo
	gitHub
	gitLab
)

const (
	codebergHost = "codeberg.org"
	gitHubHost   = "github.com"
	gitLabHost   = "gitlab.com"
)

var knownHosts = map[string]kind{codebergHost: forgejo, gitHubHost: gitHub, gitLabHost: gitLab}

// SSH over the port of HTTPS:
// https://docs.github.com/en/authentication/troubleshooting-ssh/using-ssh-over-the-https-port
// https://docs.gitlab.com/user/gitlab_com/#alternative-ssh-port
var hostsForSSH = map[string]string{"ssh.github.com": gitHubHost, "altssh.gitlab.com": gitLabHost}

type Location struct {
	kind kind
	// of the forge, "" if it is unknown
	address string
	// a repo on this machine has no host
	Host, FullName string
	AtForgeURL     bool
}

func Locate(forgeURL, address string) Location {
	name, path, overSSH := split(address)
	forgeName, _, _ := split(forgeURL)
	host, forgeHost := webHost(name), webHost(forgeName)
	if overSSH && host != forgeHost && knownHosts[host] == unknown {
		// as it is written, since ssh tells upper and lower case apart
		host = webHost(hostOfAlias(name))
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	parts := strings.Split(path, "/")
	l := Location{Host: host, FullName: path}
	switch known := knownHosts[host]; {
	case host == "" || len(parts) < 2:
		return l
	case known == gitLab, known != unknown && len(parts) == 2:
		l.kind, l.address = known, "https://"+host
	case known == unknown && host == forgeHost:
		// the forge may lie below a path
		l.kind, l.FullName = forgejo, strings.Join(parts[len(parts)-2:], "/")
	default:
		return l
	}
	// the host alone decides, whatever the user, the port and the protocol
	if host == forgeHost {
		l.AtForgeURL, l.address = true, strings.TrimSuffix(forgeURL, "/")
	}
	return l
}

func split(address string) (host, path string, overSSH bool) {
	if strings.Contains(address, "://") {
		if parsed, err := url.Parse(address); err == nil {
			return parsed.Hostname(), parsed.Path, strings.Contains(parsed.Scheme, "ssh")
		}
		return "", "", false
	}
	host, path, found := strings.Cut(address, ":")
	// a path on this machine
	if !found || strings.Contains(host, "/") {
		return "", address, false
	}
	return host[strings.LastIndex(host, "@")+1:], path, true
}

func webHost(host string) string {
	host = strings.ToLower(host)
	if web, found := hostsForSSH[host]; found {
		return web
	}
	return host
}

// ssh runs the commands of Match exec for it, which may hang: https://man.openbsd.org/ssh_config#Match
const aliasTimeLimit = 5 * time.Second

// the alias itself if ssh has no other name for it, or isn't there
func hostOfAlias(alias string) string {
	settings, _ := process.Command{TimeLimit: aliasTimeLimit}.Output("ssh", "-G", "--", alias)
	for line := range strings.Lines(settings) {
		if host, found := strings.CutPrefix(line, "hostname "); found {
			return strings.TrimSpace(host)
		}
	}
	return alias
}

func (l Location) Known() bool {
	return l.kind != unknown
}

// a known forge whose API cortex doesn't use
func (l Location) WithoutClient() bool {
	return l.kind == gitLab
}

// a known forge where cortex doesn't look for a session's fork
func (l Location) WithoutForks() bool {
	return l.kind == gitHub || l.kind == gitLab
}

func (l Location) OnGitHub() bool {
	return l.kind == gitHub
}

func Origin(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
