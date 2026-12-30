// The page where a pull request is opened in the browser: built for a known forge, read from the answer to a push elsewhere.
package forge

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// "" on an unknown forge; the target is named, since GitHub's shorter forms lead from a fork to the original project
func (l Location) RequestPage(target, branch string) string {
	compare := "/compare/" + escaped(target) + "..." + escaped(branch)
	switch l.kind {
	case forgejo:
		return l.page() + compare
	case gitHub:
		return l.page() + compare + "?expand=1"
	case gitLab:
		return l.page() + "/-/merge_requests/new?" + url.Values{"merge_request[source_branch]": {branch}}.Encode()
	}
	return ""
}

func (l Location) page() string {
	// Locate has parsed it, and it may hold a password
	address, _ := url.Parse(l.forgeAddress)
	return withoutQuery(address) + "/" + escaped(l.FullName)
}

func escaped(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2
var addressForm = regexp.MustCompile(`^[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+$`)

// of GitHub, Forgejo and Gitea, GitLab, Bitbucket
var requestPaths = regexp.MustCompile(`^((?:/[^/]+){2,}?)/(pull/new/.+|compare/.+|-/merge_requests/new|pull-requests/new)$`)

// The server chooses the text, so only the one kind of page passes, and only of this repo: after a push into a fork,
// a Forgejo names the original project. "" if there is none.
func (l Location) PrintedRequestPage(answer []string) string {
	if !strings.Contains(l.FullName, "/") {
		return ""
	}
	for _, line := range answer {
		line = strings.TrimSpace(line)
		page, err := url.Parse(line)
		if err == nil && addressForm.MatchString(line) &&
			page.Scheme == "https" && page.User == nil && page.Host != "" && strings.ToLower(page.Hostname()) == l.Host &&
			// a browser resolves the dots
			page.Path == path.Clean(page.Path) {
			parts := requestPaths.FindStringSubmatch(page.Path)
			// the forge may lie below a path that an address for SSH doesn't have
			if parts != nil && strings.HasSuffix(strings.ToLower(parts[1]), "/"+strings.ToLower(l.FullName)) {
				return line
			}
		}
	}
	return ""
}
