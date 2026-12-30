// GitHub where others open pull requests, without a token; api.go has the forge of origin, which may be GitHub as well.
package forge

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"cortex/internal/output"
)

// a variable, so that a test can point it at a stand-in
var GitHubAddress = "https://" + gitHubHost

// https://docs.github.com/en/rest/using-the-rest-api/getting-started-with-the-rest-api#headers
var gitHubHeaders = map[string]string{"Accept": "application/vnd.github+json"}

type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	URL    string `json:"html_url"`
	User   struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
}

type GitHub struct{ owner, repo string }

func NewGitHub(address string) (GitHub, error) {
	path, found := strings.CutPrefix(address, GitHubAddress+"/")
	owner, repo, whole := strings.Cut(strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git"), "/")
	if !found || !whole || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return GitHub{}, output.Problem("invalid value '"+address+"' for pr.others", GitHubAddress+"/<account>/{repo}")
	}
	return GitHub{owner, repo}, nil
}

func (g GitHub) Address() string {
	return GitHubAddress + "/" + escaped(g.owner+"/"+g.repo) + ".git"
}

func (g GitHub) Pull(number int) (PullRequest, error) {
	var pull PullRequest
	err := request(client{base: APIs[gitHubHost], headers: gitHubHeaders},
		http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", escaped(g.owner+"/"+g.repo), number), nil, &pull)
	var missing *StatusError
	if errors.As(err, &missing) && missing.Status == http.StatusNotFound {
		return pull, fmt.Errorf("#%d not found in %s/%s on %s", number, g.owner, g.repo, gitHubHost)
	}
	return pull, err
}

func PullRef(number int) string {
	return fmt.Sprintf("refs/pull/%d/head", number)
}

// both forges show the commit, and #14 would be the Forgejo's own; GitHub links this form as well:
// https://docs.github.com/en/get-started/writing-on-github/working-with-advanced-formatting/autolinked-references-and-urls
func Reference(number int) string {
	return fmt.Sprintf("GH-%d", number)
}
