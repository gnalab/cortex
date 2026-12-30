// Package forgetest stands in for the forges in tests.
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

const GitHubHost = "github.com"

type GitHub struct {
	t        *testing.T
	BareRepo string
	Address  string
	// happens once, after the API described a pull request and before anyone reads the answer
	Meanwhile func()
	page      string
	mutex     sync.Mutex
	pulls     map[int]forge.PullRequest
}

// for this test, the API of the host is at that address
func SetAPI(t *testing.T, host, address string) {
	t.Helper()
	former := forge.APIs[host]
	forge.APIs[host] = address
	t.Cleanup(func() { forge.APIs[host] = former })
}

func NewGitHub(t *testing.T, owner, repo string) *GitHub {
	t.Helper()
	address := t.TempDir()
	g := &GitHub{t: t, BareRepo: filepath.Join(address, owner, repo+".git"), pulls: map[int]forge.PullRequest{}}
	gittest.Run(t, address, "git", "init", "--quiet", "--bare", g.BareRepo)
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
	SetAPI(t, GitHubHost, server.URL)
	former := forge.GitHubAddress
	forge.GitHubAddress = address
	t.Cleanup(func() {
		server.Close()
		forge.GitHubAddress = former
	})
	return g
}

func (g *GitHub) SetPull(number int, title, login, branch, head string, from string) {
	g.t.Helper()
	gittest.Run(g.t, from, "git", "push", "--quiet", g.BareRepo, fmt.Sprintf("+%s:%s", head, forge.PullRef(number)))
	var pull forge.PullRequest
	pull.Number, pull.Title, pull.State = number, title, "open"
	pull.User.Login, pull.Head.Ref, pull.Head.SHA = login, branch, head
	pull.URL = fmt.Sprintf("%s/pull/%d", g.page, number)
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.pulls[number] = pull
}

func (g *GitHub) Close(number int) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	pull := g.pulls[number]
	pull.State = "closed"
	g.pulls[number] = pull
}
