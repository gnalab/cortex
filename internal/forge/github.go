// GitHub, only for pull requests of others: what a pull request is, read without a token, and where its commits are.
package forge

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"cortex/internal/output"
)

// GitHub's address and that of its API; a test points them at a stand-in.
var (
	GitHubAddress = "https://github.com"
	GitHubAPI     = "https://api.github.com"
)

// PullRequest is a pull request on GitHub, as far as cortex pr needs it.
type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	// URL is the pull request's page.
	URL  string `json:"html_url"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
}

// GitHub is a public repo on GitHub.
type GitHub struct{ owner, repo string }

// NewGitHub is the repo at an address such as https://github.com/owner/repo.
func NewGitHub(address string) (GitHub, error) {
	path, found := strings.CutPrefix(address, GitHubAddress+"/")
	owner, repo, whole := strings.Cut(strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git"), "/")
	if !found || !whole || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return GitHub{}, output.Problem("invalid value '"+address+"' for pr.others", GitHubAddress+"/<account>/{repo}")
	}
	return GitHub{owner, repo}, nil
}

// Address is where git fetches the repo from.
func (g GitHub) Address() string {
	return GitHubAddress + "/" + escaped(g.owner+"/"+g.repo) + ".git"
}

// Pull reads a pull request.
func (g GitHub) Pull(number int) (PullRequest, error) {
	var pull PullRequest
	err := request(client{base: GitHubAPI, headers: map[string]string{"Accept": "application/vnd.github+json"}},
		http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", escaped(g.owner+"/"+g.repo), number), nil, &pull)
	var missing *StatusError
	if errors.As(err, &missing) && missing.Status == http.StatusNotFound {
		return pull, fmt.Errorf("#%d not found in %s/%s on github.com", number, g.owner, g.repo)
	}
	return pull, err
}

// PullRef is the ref under which GitHub keeps a pull request's commits.
func PullRef(number int) string {
	return fmt.Sprintf("refs/pull/%d/head", number)
}

// Reference names a pull request or an issue on GitHub in a commit, wherever the commit is read.
// https://docs.github.com/en/get-started/writing-on-github/working-with-advanced-formatting/autolinked-references-and-urls
func Reference(number int) string {
	return fmt.Sprintf("GH-%d", number)
}
