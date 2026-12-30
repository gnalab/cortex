// The address of a repo as git has it: a URL, or host:path as SSH takes it.
package forge

import (
	"net/url"
	"strings"
)

func Locate(forgeURL, address string) (owner, repo string, there bool) {
	host, path := split(address)
	forgeHost, _ := split(forgeURL)
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	// the host alone decides, whatever the user, the port and the protocol
	if host == "" || !strings.EqualFold(host, forgeHost) || len(parts) < 2 {
		return "", "", false
	}
	return parts[len(parts)-2], parts[len(parts)-1], true
}

func split(address string) (host, path string) {
	if strings.Contains(address, "://") {
		if parsed, err := url.Parse(address); err == nil {
			return parsed.Hostname(), parsed.Path
		}
		return "", ""
	}
	host, path, found := strings.Cut(address, ":")
	// a path on this machine
	if !found || strings.Contains(host, "/") {
		return "", address
	}
	return host[strings.LastIndex(host, "@")+1:], path
}

func Origin(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
