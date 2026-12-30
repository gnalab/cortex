// The forge of one repo and its forks, whose git side are local bare repos: a Forgejo, or GitHub after At.
package forgetest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"cortex/internal/forge"
	"cortex/internal/gittest"
)

const TokenPrefix = "a-token-for-the-stand-in-of-"

// without a status, the connection ends without an answer
type Failure struct {
	Status int
	Body   string
}

type Forgejo struct {
	t              *testing.T
	remote         string
	fullName       string
	formerName     string
	remotes        map[string]string
	URL, TokenFile string
	// by the method of the request
	Fails map[string]Failure
	// what the last list of pull requests was asked for
	Asked  url.Values
	gitHub bool
	mutex  sync.Mutex
	pulls  []*forge.Pull
	writes int
}

func NewForgejo(t *testing.T, owner, repo, remote string) *Forgejo {
	t.Helper()
	name := owner + "/" + repo
	f := &Forgejo{t: t, remote: remote, fullName: name, remotes: map[string]string{name: remote}}
	f.TokenFile = f.writeToken(owner)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mutex.Lock()
		defer f.mutex.Unlock()
		if f.formerName != "" && strings.Contains(r.URL.Path, "/"+f.formerName) {
			address := strings.Replace(r.URL.String(), f.formerName, f.fullName, 1)
			http.Redirect(w, r, address, http.StatusMovedPermanently)
			return
		}
		if f.serveGit(w, r) {
			return
		}
		if f.account(r) == "" {
			http.Error(w, `{"message":"token is required"}`, http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			f.writes++
		}
		if failure, fails := f.Fails[r.Method]; fails {
			if failure.Status == 0 {
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(failure.Status)
			io.WriteString(w, failure.Body)
			return
		}
		f.api().ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	f.URL = server.URL
	return f
}

func (f *Forgejo) api() http.Handler {
	base := "/api/v1/repos/" + f.fullName
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"/forks", f.forks)
	mux.HandleFunc("GET "+base+"/pulls", f.list)
	mux.HandleFunc("POST "+base+"/pulls", f.open)
	mux.HandleFunc("PATCH "+base+"/pulls/{number}", f.edit)
	return mux
}

// over HTTP the former name is redirected, over SSH it goes on working
func (f *Forgejo) Rename(name string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.formerName, f.fullName = f.fullName, name
	delete(f.remotes, f.formerName)
	f.remotes[name] = f.remote
	for _, pull := range f.pulls {
		if pull.Head.Repo.FullName == f.formerName {
			pull.Head.Repo.FullName = name
		}
	}
}

func (f *Forgejo) writeToken(account string) string {
	f.t.Helper()
	file := filepath.Join(f.t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(TokenPrefix+account+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return file
}

func (f *Forgejo) account(r *http.Request) string {
	scheme := "token "
	if f.gitHub {
		scheme = "Bearer "
	} else if user, password, basic := r.BasicAuth(); basic && password == TokenPrefix+user {
		return user
	}
	account, known := strings.CutPrefix(r.Header.Get("Authorization"), scheme+TokenPrefix)
	if !known {
		return ""
	}
	return account
}

// from here on it is the forge on that known host, and the address is its repo's
func (f *Forgejo) At(host string) string {
	f.t.Helper()
	SetAPI(f.t, host, f.URL+"/api/v1")
	f.gitHub = host == GitHubHost
	return SSH(f.t, host, f.fullName, f.remote)
}

// a credential helper of git's with the token of an account, and the file where it writes down what it is asked
func Helper(t *testing.T, account string) (helper, asked string) {
	t.Helper()
	folder := t.TempDir()
	helper, asked = filepath.Join(folder, "helper"), filepath.Join(folder, "asked")
	gittest.Script(t, helper, fmt.Sprintf("test \"$1\" = get || exit\ncat >> %q\nprintf 'username=%s\\npassword=%s\\n'",
		asked, account, TokenPrefix+account))
	return helper, asked
}

func (f *Forgejo) Fork(account string) (remote, tokenFile string) {
	f.t.Helper()
	fork := filepath.Join(f.t.TempDir(), "fork.git")
	if output, err := exec.Command("git", "clone", "--quiet", "--bare", f.remote, fork).CombinedOutput(); err != nil {
		f.t.Fatalf("%v %s", err, output)
	}
	f.remotes[account+"/"+path.Base(f.fullName)] = fork
	return fork, f.writeToken(account)
}

func (f *Forgejo) SSH() string {
	f.t.Helper()
	return SSH(f.t, "127.0.0.1", f.fullName, f.remote)
}

func (f *Forgejo) serveGit(w http.ResponseWriter, r *http.Request) bool {
	for name, repo := range f.remotes {
		root := "/" + name + ".git"
		if !strings.HasPrefix(r.URL.Path, root+"/") {
			continue
		}
		_, password, _ := r.BasicAuth()
		account, known := strings.CutPrefix(password, TokenPrefix)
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

func (f *Forgejo) forks(w http.ResponseWriter, r *http.Request) {
	forks := []forge.Repo{}
	for name := range f.remotes {
		if name != f.fullName {
			fork := forge.Repo{FullName: name}
			fork.Permissions.Admin = path.Dir(name) == f.account(r)
			forks = append(forks, fork)
		}
	}
	f.encodePage(w, r, forks)
}

func (f *Forgejo) Pull(number int) forge.Pull {
	f.t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if number < 1 || number > len(f.pulls) {
		f.t.Fatalf("there is no pull request #%d", number)
	}
	return *f.pulls[number-1]
}

func (f *Forgejo) Propose(head, base, title string) {
	f.t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if _, found := f.add(head, base, title, ""); !found {
		f.t.Fatalf("there is no branch %s", head)
	}
}

func (f *Forgejo) MergeInBrowser(number int) {
	f.t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	pull := f.pulls[number-1]
	f.followBranches()
	for _, step := range [][]string{
		{"-C", f.remote, "merge-base", "--is-ancestor", pull.Base.Ref, pull.Head.SHA},
		{"-C", f.remote, "update-ref", "refs/heads/" + pull.Base.Ref, pull.Head.SHA},
		{"-C", f.remotes[pull.Head.Repo.FullName], "update-ref", "-d", "refs/heads/" + pull.Head.Ref},
	} {
		if output, err := exec.Command("git", step...).CombinedOutput(); err != nil {
			f.t.Fatalf("git %v: %v %s", step, err, output)
		}
	}
	pull.State = "closed"
}

func (f *Forgejo) followBranches() {
	for _, pull := range f.pulls {
		if pull.State != "open" {
			continue
		}
		if commit, ok := f.commit(pull.Head.Repo.FullName, pull.Head.Ref); ok {
			pull.Head.SHA = commit
		}
	}
}

func (f *Forgejo) commit(repo, branch string) (string, bool) {
	commit, err := exec.Command("git", "-C", f.remotes[repo], "rev-parse", "--verify", "--quiet",
		"refs/heads/"+branch).Output()
	return strings.TrimSpace(string(commit)), err == nil
}

func (f *Forgejo) WriteCount() int {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.writes
}

func (f *Forgejo) list(w http.ResponseWriter, r *http.Request) {
	f.followBranches()
	var open []forge.Pull
	f.Asked = r.URL.Query()
	head := f.Asked.Get("head")
	for _, pull := range f.pulls {
		// GitHub ignores a head without an account
		other := f.gitHub && strings.Contains(head, ":") && head != path.Dir(pull.Head.Repo.FullName)+":"+pull.Head.Ref
		if pull.State == "open" && !other {
			open = append(open, *pull)
		}
	}
	f.encodePage(w, r, open)
}

func (f *Forgejo) encodePage[T any](w http.ResponseWriter, r *http.Request, entries []T) {
	number, _ := strconv.Atoi(r.FormValue("page"))
	size := "limit"
	if f.gitHub {
		size = "per_page"
	}
	limit, err := strconv.Atoi(r.FormValue(size))
	if err != nil {
		limit = 30
	}
	start := min((max(number, 1)-1)*limit, len(entries))
	json.NewEncoder(w).Encode(entries[start:min(start+limit, len(entries))])
}

func (f *Forgejo) open(w http.ResponseWriter, r *http.Request) {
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

func (f *Forgejo) add(head, base, title, text string) (*forge.Pull, bool) {
	repo, branch := f.fullName, head
	if account, name, forked := strings.Cut(head, ":"); forked {
		repo, branch = account+"/"+path.Base(f.fullName), name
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
