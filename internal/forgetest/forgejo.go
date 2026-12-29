// The Forgejo for one repo whose git side is a local bare repo: pull requests, statuses and the fast-forward merge,
// with the two ways its merge can fail to happen.
package forgetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cortex/internal/forge"
)

// token is the token the stand-in takes; anything else is refused.
const token = "a-token-for-the-stand-in"

// Forgejo answers like the Forgejo for one repo. A pull request's check turns to Check after CheckAfter: success,
// failure, cancelled, or pending without one. A merge
// scheduled with merge_when_checks_succeed happens only on a success that comes after the schedule, as the Forgejo
// does; with MergeFails, that merge drops the schedule without a word and a direct merge is refused.
type Forgejo struct {
	t      *testing.T
	remote string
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
	text              string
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
	return f.pulls[number-1].text
}

// NewForgejo stands in for the Forgejo of owner/repo until the test ends; remote is the bare repo its git side is.
func NewForgejo(t *testing.T, owner, repo, remote string) *Forgejo {
	t.Helper()
	f := &Forgejo{t: t, remote: remote, Check: "success", TokenFile: filepath.Join(t.TempDir(), "token")}
	if err := os.WriteFile(f.TokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/repos/" + owner + "/" + repo
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"/pulls", f.list)
	mux.HandleFunc("POST "+base+"/pulls", f.open)
	mux.HandleFunc("GET "+base+"/pulls/{number}", f.read)
	mux.HandleFunc("PATCH "+base+"/pulls/{number}", f.edit)
	mux.HandleFunc("POST "+base+"/pulls/{number}/merge", f.merge)
	mux.HandleFunc("GET "+base+"/commits/{commit}/status", f.status)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token "+token {
			http.Error(w, `{"message":"token is required"}`, http.StatusUnauthorized)
			return
		}
		f.mutex.Lock()
		defer f.mutex.Unlock()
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
	if exec.Command("git", "-C", f.remote, "merge-base", "--is-ancestor", "main", pull.Head.SHA).Run() != nil {
		return false
	}
	run := func(arguments ...string) {
		if output, err := exec.Command("git", append([]string{"-C", f.remote}, arguments...)...).CombinedOutput(); err != nil {
			f.t.Errorf("git %v: %v %s", arguments, err, output)
		}
	}
	run("update-ref", "refs/heads/"+pull.Base.Ref, pull.Head.SHA)
	if pull.deleteBranch {
		run("update-ref", "-d", "refs/heads/"+pull.Head.Ref)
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
	var open []forge.Pull
	for _, pull := range f.pulls {
		if pull.State == "open" {
			open = append(open, pull.Pull)
		}
	}
	json.NewEncoder(w).Encode(open)
}

func (f *Forgejo) open(w http.ResponseWriter, r *http.Request) {
	if f.OpenFails > 0 {
		f.OpenFails--
		http.Error(w, `{"message":"bad gateway"}`, http.StatusBadGateway)
		return
	}
	var body struct{ Head, Base, Title, Body string }
	json.NewDecoder(r.Body).Decode(&body)
	head, err := exec.Command("git", "-C", f.remote, "rev-parse", "refs/heads/"+body.Head).Output()
	if err != nil {
		http.Error(w, `{"message":"no such branch"}`, http.StatusNotFound)
		return
	}
	pull := &pullRequest{opened: time.Now(), text: body.Body}
	pull.Number, pull.State = len(f.pulls)+1, "open"
	pull.URL = fmt.Sprintf("%s/pulls/%d", f.URL, pull.Number)
	pull.Head.Ref, pull.Head.SHA, pull.Base.Ref = body.Head, strings.TrimSpace(string(head)), body.Base
	f.pulls = append(f.pulls, pull)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(pull.Pull)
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
	var body struct{ State string }
	json.NewDecoder(r.Body).Decode(&body)
	if pull == nil || pull.Merged {
		http.Error(w, `{"message":"no such pull request"}`, http.StatusNotFound)
		return
	}
	if body.State != "" {
		pull.State = body.State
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
