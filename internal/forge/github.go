// GitHub, only for pull requests of others: what a pull request is, read without a token, and where its commits are.
package forge

import (
	"fmt"
	"net/http"
	"net/url"
)

// GitHub's address and that of its API; a test points them at a stand-in.
var (
	GitHubAddress = "https://github.com"
	GitHubAPI     = "https://api.github.com"
)

// PullRequest is a pull request on GitHub, as far as cortex merge needs it.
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

// GitHubRepo is the address to fetch a repo from, the same account's as on the forge.
func GitHubRepo(owner, repo string) string {
	return fmt.Sprintf("%s/%s/%s.git", GitHubAddress, url.PathEscape(owner), url.PathEscape(repo))
}

// PullRef is the ref under which GitHub keeps a pull request's commits.
func PullRef(number int) string {
	return fmt.Sprintf("refs/pull/%d/head", number)
}

// GitHubPull reads a pull request of a public repo.
func GitHubPull(owner, repo string, number int) (PullRequest, error) {
	var pull PullRequest
	err := request(client{base: GitHubAPI, headers: map[string]string{"Accept": "application/vnd.github+json"}},
		http.MethodGet, fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number), nil, &pull)
	return pull, err
}
