// The address of a repo, as git has it, taken apart: a URL, or host:path as SSH takes it.
package forge

import (
	"net/url"
	"strings"
)

// Locate finds the repo that git's address names on the forge at forgeURL, as its account and its name, and tells
// whether it lies there: the hosts are the same, whatever the user, the port and the protocol.
func Locate(forgeURL, address string) (owner, repo string, there bool) {
	host, path := split(address)
	forgeHost, _ := split(forgeURL)
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if host == "" || !strings.EqualFold(host, forgeHost) || len(parts) < 2 {
		return "", "", false
	}
	return parts[len(parts)-2], parts[len(parts)-1], true
}

// split is the host and the path of an address; a path on this machine has no host.
func split(address string) (host, path string) {
	if strings.Contains(address, "://") {
		if parsed, err := url.Parse(address); err == nil {
			return parsed.Hostname(), parsed.Path
		}
		return "", ""
	}
	host, path, found := strings.Cut(address, ":")
	if !found || strings.Contains(host, "/") {
		return "", address
	}
	return host[strings.LastIndex(host, "@")+1:], path
}

// Origin is the protocol and the host of an address, with its port, which is what a key for the forge holds for.
func Origin(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
