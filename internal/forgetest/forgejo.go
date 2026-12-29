// The Forgejo for one repo and its forks, whose git side are local bare repos: pull requests, statuses and the
// fast-forward merge, with the two ways its merge can fail to happen, and git over HTTPS and SSH.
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
	"time"

	"cortex/internal/forge"
)

// Token starts the token of every account, which its name ends; anything else is refused.
const Token = "a-token-for-the-stand-in-of-"

// Forgejo answers like the Forgejo for one repo. A pull request's check turns to Check after CheckAfter: success,
// failure, cancelled, or pending without one. A merge
// scheduled with merge_when_checks_succeed happens only on a success that comes after the schedule, as the Forgejo
// does; with MergeFails, that merge drops the schedule without a word and a direct merge is refused.
type Forgejo struct {
	t      *testing.T
	remote string
	// name is the repo's, as owner/repo.
	name string
	// repos are the bare repos of the git side by their names, the repo itself and its forks.
	repos map[string]string
	// URL is the address to put into forge.url, TokenFile that of a file with the token.
	URL, TokenFile string
	CheckAfter     time.Duration
	Check          string
	MergeFails     bool
	// OpenFails is how many of the next pull requests the forge refuses to open, with 502.
	OpenFails int
	mutex     sync.Mutex
	pulls     []*pullRequest
	// Writes are the requests that would change something, as method and path.
	Writes []string
}

type pullRequest struct {
	forge.Pull
	opened, scheduled time.Time
	deleteBranch      bool
}

// Text is the text a pull request was opened with.
func (f *Forgejo) Text(number int) string {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if number < 1 || number > len(f.pulls) {
		return ""
	}
	return f.pulls[number-1].Body
}

// NewForgejo stands in for the Forgejo of owner/repo until the test ends; remote is the bare repo its git side is.
func NewForgejo(t *testing.T, owner, repo, remote string) *Forgejo {
	t.Helper()
	name := owner + "/" + repo
	f := &Forgejo{t: t, remote: remote, name: name, repos: map[string]string{name: remote}, Check: "success"}
	f.TokenFile = f.token(owner)
	base := "/api/v1/repos/" + f.name
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"/forks", f.forks)
	mux.HandleFunc("GET "+base+"/pulls", f.list)
	mux.HandleFunc("POST "+base+"/pulls", f.open)
	mux.HandleFunc("GET "+base+"/pulls/{number}", f.read)
	mux.HandleFunc("PATCH "+base+"/pulls/{number}", f.edit)
	mux.HandleFunc("POST "+base+"/pulls/{number}/merge", f.merge)
	mux.HandleFunc("GET "+base+"/commits/{commit}/status", f.status)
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
			f.Writes = append(f.Writes, r.Method+" "+strings.TrimPrefix(r.URL.Path, base))
		}
		f.happen()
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
	return f.pulls[number-1].Pull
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
	pull.deleteBranch = true
	f.refresh()
	if !f.fastForward(pull) {
		f.t.Fatalf("pull request #%d isn't on top of %s", number, pull.Base.Ref)
	}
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
	return len(f.Writes)
}

// SetCheck changes how the checks of the pull requests end, counted from when each was opened.
func (f *Forgejo) SetCheck(check string, after time.Duration) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.Check, f.CheckAfter = check, after
}

// state is the state of a pull request's check at a time.
func (f *Forgejo) state(pull *pullRequest, at time.Time) string {
	if at.Before(pull.opened.Add(f.CheckAfter)) || f.Check == "" {
		return "pending"
	}
	if f.Check == cancelled {
		return "failure"
	}
	return f.Check
}

// cancelled is a job's state that the Forgejo gives its commit status as failure, with a description of its own.
const cancelled = "cancelled"

// descriptions are those the Forgejo writes for a job's state.
var descriptions = map[string]string{"success": "Successful in 12s", "failure": "Failing after 12s",
	cancelled: forge.Cancelled, "": "Waiting to run"}

// happen merges a scheduled pull request whose check turned to success after the schedule.
func (f *Forgejo) happen() {
	for _, pull := range f.pulls {
		green := pull.opened.Add(f.CheckAfter)
		if pull.scheduled.IsZero() || pull.Merged || f.Check != "success" || time.Now().Before(green) {
			continue
		}
		if green.Before(pull.scheduled) {
			continue
		}
		pull.scheduled = time.Time{}
		if !f.MergeFails {
			f.fastForward(pull)
		}
	}
}

func (f *Forgejo) fastForward(pull *pullRequest) bool {
	if exec.Command("git", "-C", f.remote, "merge-base", "--is-ancestor", pull.Base.Ref, pull.Head.SHA).Run() != nil {
		return false
	}
	run := func(repo string, arguments ...string) {
		if output, err := exec.Command("git", append([]string{"-C", repo}, arguments...)...).CombinedOutput(); err != nil {
			f.t.Errorf("git %v: %v %s", arguments, err, output)
		}
	}
	run(f.remote, "update-ref", "refs/heads/"+pull.Base.Ref, pull.Head.SHA)
	if pull.deleteBranch {
		run(f.repos[pull.Head.Repo.FullName], "update-ref", "-d", "refs/heads/"+pull.Head.Ref)
	}
	pull.Merged, pull.State = true, "closed"
	return true
}

func (f *Forgejo) find(r *http.Request) *pullRequest {
	var number int
	fmt.Sscan(r.PathValue("number"), &number)
	if number < 1 || number > len(f.pulls) {
		return nil
	}
	return f.pulls[number-1]
}

func (f *Forgejo) list(w http.ResponseWriter, r *http.Request) {
	f.refresh()
	var open []forge.Pull
	for _, pull := range f.pulls {
		if pull.State == "open" {
			open = append(open, pull.Pull)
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
	if f.OpenFails > 0 {
		f.OpenFails--
		http.Error(w, `{"message":"bad gateway"}`, http.StatusBadGateway)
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
	json.NewEncoder(w).Encode(pull.Pull)
}

// add opens a pull request, if its branch exists: of the repo itself, or of an account's fork as account:branch.
func (f *Forgejo) add(head, base, title, text string) (*pullRequest, bool) {
	repo, branch := f.name, head
	if account, name, forked := strings.Cut(head, ":"); forked {
		repo, branch = account+"/"+path.Base(f.name), name
	}
	commit, found := f.commit(repo, branch)
	if !found {
		return nil, false
	}
	pull := &pullRequest{opened: time.Now()}
	pull.Number, pull.State = len(f.pulls)+1, "open"
	pull.URL = fmt.Sprintf("%s/pulls/%d", f.URL, pull.Number)
	pull.Title, pull.Body = title, text
	pull.Head.Ref, pull.Head.SHA, pull.Head.Repo.FullName, pull.Base.Ref = branch, commit, repo, base
	f.pulls = append(f.pulls, pull)
	return pull, true
}

func (f *Forgejo) read(w http.ResponseWriter, r *http.Request) {
	pull := f.find(r)
	if pull == nil {
		http.NotFound(w, r)
		return
	}
	json.NewEncoder(w).Encode(pull.Pull)
}

func (f *Forgejo) edit(w http.ResponseWriter, r *http.Request) {
	pull := f.find(r)
	var body struct {
		State       string
		Title, Body *string
	}
	json.NewDecoder(r.Body).Decode(&body)
	if pull == nil || pull.Merged {
		http.Error(w, `{"message":"no such pull request"}`, http.StatusNotFound)
		return
	}
	if body.State != "" {
		pull.State = body.State
	}
	if body.Title != nil {
		pull.Title = *body.Title
	}
	if body.Body != nil {
		pull.Body = *body.Body
	}
	json.NewEncoder(w).Encode(pull.Pull)
}

func (f *Forgejo) merge(w http.ResponseWriter, r *http.Request) {
	pull := f.find(r)
	var body struct {
		Do           string
		WhenGreen    bool   `json:"merge_when_checks_succeed"`
		DeleteBranch bool   `json:"delete_branch_after_merge"`
		HeadCommitID string `json:"head_commit_id"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	if pull == nil || body.Do != "fast-forward-only" || body.HeadCommitID != pull.Head.SHA {
		http.Error(w, `{"message":"bad merge"}`, http.StatusUnprocessableEntity)
		return
	}
	pull.deleteBranch = body.DeleteBranch
	if body.WhenGreen {
		// it only schedules, even when the check is green already
		pull.scheduled = time.Now()
		w.WriteHeader(http.StatusCreated)
		return
	}
	if f.state(pull, time.Now()) != "success" || f.MergeFails || !f.fastForward(pull) {
		http.Error(w, `{"message":"Please try again later"}`, http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (f *Forgejo) status(w http.ResponseWriter, r *http.Request) {
	commit := r.PathValue("commit")
	var status forge.Status
	for _, pull := range f.pulls {
		if pull.Head.SHA == commit {
			status.State = f.state(pull, time.Now())
			description := descriptions[""]
			if status.State != "pending" {
				description = descriptions[f.Check]
			}
			status.Statuses = append(status.Statuses, forge.Check{Context: "ci / check (pull_request)", Status: status.State,
				Description: description, TargetURL: fmt.Sprintf("%s/actions/runs/%d/jobs/0", f.URL, pull.Number)})
		}
	}
	json.NewEncoder(w).Encode(status)
}
