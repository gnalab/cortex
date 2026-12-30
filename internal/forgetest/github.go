// Package forgetest stands in for the forges in tests: a local repo for git and an HTTP server for the API.
package forgetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"cortex/internal/forge"
	"cortex/internal/gittest"
)

// GitHub is GitHub for one repo: a bare repo to fetch pull requests from, and the API that describes them.
type GitHub struct {
	t *testing.T
	// Repo is the bare repo, which a test pushes main and the pull requests' commits to.
	Repo string
	// Address is the repo's, to put into pr.others.
	Address string
	// Meanwhile, if set, happens once after the API described a pull request and before anyone reads the answer.
	Meanwhile func()
	// page is the repo's address on the stand-in, under which a pull request has its page.
	page  string
	mutex sync.Mutex
	pulls map[int]forge.PullRequest
}

// NewGitHub stands in for GitHub until the test ends, for the repo owner/repo.
func NewGitHub(t *testing.T, owner, repo string) *GitHub {
	t.Helper()
	address := t.TempDir()
	g := &GitHub{t: t, Repo: filepath.Join(address, owner, repo+".git"), pulls: map[int]forge.PullRequest{}}
	gittest.Run(t, address, "git", "init", "--quiet", "--bare", g.Repo)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/"+owner+"/"+repo+"/pulls/{number}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("GitHub got a token")
		}
		var number int
		fmt.Sscan(r.PathValue("number"), &number)
		g.mutex.Lock()
		pull, ok := g.pulls[number]
		meanwhile := g.Meanwhile
		g.Meanwhile = nil
		g.mutex.Unlock()
		if meanwhile != nil {
			meanwhile()
		}
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(pull)
	})
	server := httptest.NewServer(mux)
	g.Address = address + "/" + owner + "/" + repo
	g.page = server.URL + "/" + owner + "/" + repo
	formerAddress, formerAPI := forge.GitHubAddress, forge.GitHubAPI
	forge.GitHubAddress, forge.GitHubAPI = address, server.URL
	t.Cleanup(func() {
		server.Close()
		forge.GitHubAddress, forge.GitHubAPI = formerAddress, formerAPI
	})
	return g
}

// Pull opens a pull request of login from its branch, whose last commit is head, in the repo at from; an open one gets
// the new commit.
func (g *GitHub) Pull(number int, title, login, branch, head string, from string) {
	g.t.Helper()
	gittest.Run(g.t, from, "git", "push", "--quiet", g.Repo, fmt.Sprintf("+%s:%s", head, forge.PullRef(number)))
	var pull forge.PullRequest
	pull.Number, pull.Title, pull.State = number, title, "open"
	pull.User.Login, pull.Head.Ref, pull.Head.SHA = login, branch, head
	pull.URL = fmt.Sprintf("%s/pull/%d", g.page, number)
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.pulls[number] = pull
}

// Close closes the pull request, as its author or the owner could before cortex takes it.
func (g *GitHub) Close(number int) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	pull := g.pulls[number]
	pull.State = "closed"
	g.pulls[number] = pull
}
