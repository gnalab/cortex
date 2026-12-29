// The Forgejo for one repo and its forks, whose git side are local bare repos: pull requests, and git over HTTPS and SSH.
package forgetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"cortex/internal/forge"
)

// Token starts the token of every account, which its name ends; anything else is refused.
const Token = "a-token-for-the-stand-in-of-"

// Forgejo answers like the Forgejo for one repo.
type Forgejo struct {
	t      *testing.T
	remote string
	// name is the repo's, as owner/repo.
	name string
	// repos are the bare repos of the git side by their names, the repo itself and its forks.
	repos map[string]string
	// URL is the address to put into forge.url, TokenFile that of a file with the token.
	URL, TokenFile string
	// OpenFails has the forge refuse to open a pull request.
	OpenFails bool
	mutex     sync.Mutex
	pulls     []*forge.Pull
	// writes counts the requests that would change something.
	writes int
}

// NewForgejo stands in for the Forgejo of owner/repo until the test ends; remote is the bare repo its git side is.
func NewForgejo(t *testing.T, owner, repo, remote string) *Forgejo {
	t.Helper()
	name := owner + "/" + repo
	f := &Forgejo{t: t, remote: remote, name: name, repos: map[string]string{name: remote}}
	f.TokenFile = f.token(owner)
	base := "/api/v1/repos/" + f.name
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"/forks", f.forks)
	mux.HandleFunc("GET "+base+"/pulls", f.list)
	mux.HandleFunc("POST "+base+"/pulls", f.open)
	mux.HandleFunc("PATCH "+base+"/pulls/{number}", f.edit)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mutex.Lock()
		defer f.mutex.Unlock()
		if f.git(w, r) {
			return
		}
		if account(r) == "" {
			http.Error(w, `{"message":"token is required"}`, http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			f.writes++
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	f.URL = server.URL
	return f
}

// token writes the token of an account into a file, and returns its path.
func (f *Forgejo) token(account string) string {
	f.t.Helper()
	file := filepath.Join(f.t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(Token+account+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return file
}

// account is whose token a request to the API carries.
func account(r *http.Request) string {
	account, known := strings.CutPrefix(r.Header.Get("Authorization"), "token "+Token)
	if !known {
		return ""
	}
	return account
}

// Fork makes the fork of an account, a contributor that may only read the repo, and returns its bare repo and the file
// with the account's token.
func (f *Forgejo) Fork(account string) (remote, tokenFile string) {
	f.t.Helper()
	fork := filepath.Join(f.t.TempDir(), "fork.git")
	if output, err := exec.Command("git", "clone", "--quiet", "--bare", f.remote, fork).CombinedOutput(); err != nil {
		f.t.Fatalf("%v %s", err, output)
	}
	f.repos[account+"/"+path.Base(f.name)] = fork
	return fork, f.token(account)
}

// SSH is the repo's address as SSH takes it. Git reaches it from here with the owner's rights, and nothing else.
func (f *Forgejo) SSH() string {
	f.t.Helper()
	script := filepath.Join(f.t.TempDir(), "ssh")
	// the last argument is the program on the other side and the quoted path it gets
	content := fmt.Sprintf("#!/bin/sh\nfor line; do :; done\neval \"set -- $line\"\n"+
		"test \"$2\" = %q || exit 1\nexec git \"${1#git-}\" %q\n", f.name+".git", f.remote)
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.t.Setenv("GIT_SSH_COMMAND", script)
	f.t.Setenv("GIT_SSH_VARIANT", "simple")
	return "git@127.0.0.1:" + f.name + ".git"
}

// git serves the git side over HTTP, if the request is for it: with a token, to read, and to write into the account's
// own repo.
func (f *Forgejo) git(w http.ResponseWriter, r *http.Request) bool {
	for name, repo := range f.repos {
		root := "/" + name + ".git"
		if !strings.HasPrefix(r.URL.Path, root+"/") {
			continue
		}
		_, password, _ := r.BasicAuth()
		account, known := strings.CutPrefix(password, Token)
		switch {
		case !known:
			w.Header().Set("WWW-Authenticate", `Basic realm="the stand-in"`)
			http.Error(w, "sign in", http.StatusUnauthorized)
			return true
		case strings.Contains(r.URL.String(), "git-receive-pack") && account != path.Dir(name):
			http.Error(w, "read only", http.StatusForbidden)
			return true
		}
		programs, err := exec.Command("git", "--exec-path").Output()
		if err != nil {
			f.t.Error(err)
		}
		(&cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(programs)), "git-http-backend"), Root: root, Env: []string{
			"GIT_PROJECT_ROOT=" + repo, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + account}}).ServeHTTP(w, r)
		return true
	}
	return false
}

// forks lists the forks with what the token's account may do there.
func (f *Forgejo) forks(w http.ResponseWriter, r *http.Request) {
	forks := []forge.Repo{}
	for name := range f.repos {
		if name != f.name {
			fork := forge.Repo{FullName: name}
			fork.Permissions.Admin = path.Dir(name) == account(r)
			forks = append(forks, fork)
		}
	}
	encodePage(w, r, forks)
}

// Pull is a pull request as it is now.
func (f *Forgejo) Pull(number int) forge.Pull {
	f.t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if number < 1 || number > len(f.pulls) {
		f.t.Fatalf("there is no pull request #%d", number)
	}
	return *f.pulls[number-1]
}

// Propose opens a pull request of head into base, as someone does in the browser.
func (f *Forgejo) Propose(head, base, title string) {
	f.t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if _, found := f.add(head, base, title, ""); !found {
		f.t.Fatalf("there is no branch %s", head)
	}
}

// Click merges a pull request as the owner does in the browser, which deletes its branch.
func (f *Forgejo) Click(number int) {
	f.t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	pull := f.pulls[number-1]
	f.refresh()
	for _, step := range [][]string{
		{"-C", f.remote, "merge-base", "--is-ancestor", pull.Base.Ref, pull.Head.SHA},
		{"-C", f.remote, "update-ref", "refs/heads/" + pull.Base.Ref, pull.Head.SHA},
		{"-C", f.repos[pull.Head.Repo.FullName], "update-ref", "-d", "refs/heads/" + pull.Head.Ref},
	} {
		if output, err := exec.Command("git", step...).CombinedOutput(); err != nil {
			f.t.Fatalf("git %v: %v %s", step, err, output)
		}
	}
	pull.State = "closed"
}

// refresh has the open pull requests follow their branches, as after a push.
func (f *Forgejo) refresh() {
	for _, pull := range f.pulls {
		if pull.State != "open" {
			continue
		}
		if commit, ok := f.commit(pull.Head.Repo.FullName, pull.Head.Ref); ok {
			pull.Head.SHA = commit
		}
	}
}

// commit is the commit of a branch in one of the repos.
func (f *Forgejo) commit(repo, branch string) (string, bool) {
	commit, err := exec.Command("git", "-C", f.repos[repo], "rev-parse", "--verify", "--quiet",
		"refs/heads/"+branch).Output()
	return strings.TrimSpace(string(commit)), err == nil
}

// WriteCount is how many requests would have changed something.
func (f *Forgejo) WriteCount() int {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.writes
}

func (f *Forgejo) list(w http.ResponseWriter, r *http.Request) {
	f.refresh()
	var open []forge.Pull
	for _, pull := range f.pulls {
		if pull.State == "open" {
			open = append(open, *pull)
		}
	}
	encodePage(w, r, open)
}

// encodePage answers with the page of a list that the request asks for, as the Forgejo gives it.
func encodePage[T any](w http.ResponseWriter, r *http.Request, entries []T) {
	number, _ := strconv.Atoi(r.FormValue("page"))
	limit, _ := strconv.Atoi(r.FormValue("limit"))
	start := min((max(number, 1)-1)*limit, len(entries))
	json.NewEncoder(w).Encode(entries[start:min(start+limit, len(entries))])
}

func (f *Forgejo) open(w http.ResponseWriter, r *http.Request) {
	if f.OpenFails {
		http.Error(w, `{"message":"not this one"}`, http.StatusUnprocessableEntity)
		return
	}
	var body struct{ Head, Base, Title, Body string }
	json.NewDecoder(r.Body).Decode(&body)
	pull, found := f.add(body.Head, body.Base, body.Title, body.Body)
	if !found {
		http.Error(w, `{"message":"no such branch"}`, http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(pull)
}

// add opens a pull request, if its branch exists: of the repo itself, or of an account's fork as account:branch.
func (f *Forgejo) add(head, base, title, text string) (*forge.Pull, bool) {
	repo, branch := f.name, head
	if account, name, forked := strings.Cut(head, ":"); forked {
		repo, branch = account+"/"+path.Base(f.name), name
	}
	commit, found := f.commit(repo, branch)
	if !found {
		return nil, false
	}
	pull := &forge.Pull{Number: len(f.pulls) + 1, Title: title, Body: text, State: "open"}
	pull.URL = fmt.Sprintf("%s/pulls/%d", f.URL, pull.Number)
	pull.Head.Ref, pull.Head.SHA, pull.Head.Repo.FullName, pull.Base.Ref = branch, commit, repo, base
	f.pulls = append(f.pulls, pull)
	return pull, true
}

func (f *Forgejo) edit(w http.ResponseWriter, r *http.Request) {
	number, _ := strconv.Atoi(r.PathValue("number"))
	if number < 1 || number > len(f.pulls) {
		http.Error(w, `{"message":"no such pull request"}`, http.StatusNotFound)
		return
	}
	pull := f.pulls[number-1]
	var body struct{ Title, Body string }
	json.NewDecoder(r.Body).Decode(&body)
	pull.Title, pull.Body = body.Title, body.Body
	json.NewEncoder(w).Encode(pull)
}
