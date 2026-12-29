// The Forgejo that takes the pull requests: find, open and update one, have it merged once the check is green, and read
// its state. https://forgejo.org/docs/latest/user/api-usage/
package forge

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"cortex/internal/git"
)

// Wait is how long cortex waits for the merge, how often it looks, and how long a green check may stand without the
// merge before cortex merges itself; a test shortens them.
var Wait = struct{ Limit, Poll, Grace time.Duration }{30 * time.Minute, 5 * time.Second, 10 * time.Second}

// fastForward is the only way of merging that keeps the commit cortex made.
const fastForward = "fast-forward-only"

// Token is a key for the forge, and the setting that names its file, which errors name instead of the key.
type Token struct{ key, setting string }

// ReadToken reads the token from the file that a setting names.
func ReadToken(file, setting string) (Token, error) {
	text, err := os.ReadFile(file)
	key := strings.TrimSpace(string(text))
	if err != nil || key == "" {
		return Token{}, errors.New("no token in " + file + " (" + setting + ")")
	}
	return Token{key: key, setting: setting}, nil
}

// SignedIn is the repo whose git signs in with the token at the forge at address, and nowhere else.
func (t Token) SignedIn(repo *git.Repo, address string) *git.Repo {
	return repo.WithPassword(Origin(address), t.key)
}

// Forgejo is one repo on the Forgejo, with the token that may open and merge its pull requests.
type Forgejo struct {
	client
	// address is the forge's.
	address string
	token   Token
	// name is the repo's, with its account, as owner/repo.
	name string
}

// Pull is a pull request on the Forgejo, as far as cortex needs it.
type Pull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	URL    string `json:"html_url"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	Head   struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
		// Repo is the one the branch lies in: the pull request's own, or a fork.
		Repo Repo `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// Repo is a repo on the Forgejo, by its name with its account, as owner/repo.
type Repo struct {
	FullName string `json:"full_name"`
	// Permissions are those of the token's account.
	Permissions struct {
		Admin bool `json:"admin"`
	} `json:"permissions"`
}

// Status is the combined state of a commit's checks: pending, success, error or failure.
type Status struct {
	State    string  `json:"state"`
	Statuses []Check `json:"statuses"`
}

// Check is the state of one check of a commit, what the forge says about it, and where its run is.
type Check struct {
	Context     string `json:"context"`
	Status      string `json:"status"`
	Description string `json:"description"`
	TargetURL   string `json:"target_url"`
}

// Cancelled is the description of a job that was canceled, by hand or because no runner took it in time; its state is
// failure, as that of a step that fails, whose description is another.
// https://codeberg.org/forgejo/forgejo/src/branch/forgejo/services/actions/commit_status.go
const Cancelled = "Has been cancelled"

// Faulty tells whether the check failed in what it checked, rather than being canceled or ending in an error of the forge.
func (c Check) Faulty() bool {
	return c.Status == "failure" && c.Description != Cancelled
}

// NewForgejo is the repo of owner on the Forgejo at address, with a token.
func NewForgejo(address, owner, repo string, token Token) *Forgejo {
	address = strings.TrimSuffix(address, "/")
	return &Forgejo{
		client:  client{base: address + "/api/v1", headers: map[string]string{"Authorization": "token " + token.key}},
		address: address,
		token:   token,
		name:    owner + "/" + repo,
	}
}

// Name is the repo's name with its account, as owner/repo.
func (f *Forgejo) Name() string {
	return f.name
}

// Address is where git reaches a repo of the forge over HTTPS, given as owner/repo.
func (f *Forgejo) Address(name string) string {
	return f.address + "/" + escaped(name) + ".git"
}

// escaped is owner/repo as a part of a path.
func escaped(name string) string {
	owner, repo, _ := strings.Cut(name, "/")
	return url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

// request is a request to the API about the repo, at a path below the repo's own.
func (f *Forgejo) request(method, path string, body, into any) error {
	err := request(f.client, method, "/repos/"+escaped(f.name)+path, body, into)
	var refused *StatusError
	if errors.As(err, &refused) && refused.Status == http.StatusUnauthorized {
		return errors.New("the forge refused the token (" + f.token.setting + ")")
	}
	return err
}

// pageSize is how many entries of a list the Forgejo gives at once; it may give fewer.
const pageSize = 50

// all reads a list at path to its end, page by page.
func all[T any](f *Forgejo, path string, query url.Values) ([]T, error) {
	var entries []T
	query.Set("limit", strconv.Itoa(pageSize))
	for number := 1; ; number++ {
		query.Set("page", strconv.Itoa(number))
		var page []T
		if err := f.request(http.MethodGet, path+"?"+query.Encode(), nil, &page); err != nil || len(page) == 0 {
			return entries, err
		}
		entries = append(entries, page...)
	}
}

// Pulls is the path of the pull requests, and of one of them with its number.
func Pulls(number ...int) string {
	if len(number) == 0 {
		return "/pulls"
	}
	return fmt.Sprintf("/pulls/%d", number[0])
}

// MergePath is the path that merges a pull request.
func MergePath(number int) string {
	return Pulls(number) + "/merge"
}

// OpenPulls are the open pull requests into base from a branch of the repo from, given as owner/repo; one from
// another repo may have a branch of the same name.
func (f *Forgejo) OpenPulls(base, from string) ([]Pull, error) {
	pulls, err := all[Pull](f, Pulls(), url.Values{"state": {"open"}})
	return slices.DeleteFunc(pulls, func(pull Pull) bool {
		return pull.Base.Ref != base || !strings.EqualFold(pull.Head.Repo.FullName, from)
	}), err
}

// OwnFork is the fork of the repo that the token's account made, as owner/repo, and whether there is one. An account
// that another one let write into its fork is no admin there.
func (f *Forgejo) OwnFork() (string, bool, error) {
	forks, err := all[Repo](f, "/forks", url.Values{})
	for _, fork := range forks {
		if fork.Permissions.Admin {
			return fork.FullName, true, nil
		}
	}
	return "", false, err
}

// Head is how a pull request names a branch of the repo from, given as owner/repo.
func (f *Forgejo) Head(from, branch string) string {
	if strings.EqualFold(from, f.name) {
		return branch
	}
	owner, _, _ := strings.Cut(from, "/")
	return owner + ":" + branch
}

// Open opens a pull request of head into base.
func (f *Forgejo) Open(head, base, title, body string) (Pull, error) {
	var pull Pull
	err := f.request(http.MethodPost, Pulls(), map[string]string{
		"head": head, "base": base, "title": title, "body": body,
	}, &pull)
	return pull, err
}

// Read is a pull request's current state.
func (f *Forgejo) Read(number int) (Pull, error) {
	var pull Pull
	err := f.request(http.MethodGet, Pulls(number), nil, &pull)
	return pull, err
}

// Merge merges a pull request fast-forward only and deletes its branch; with whenGreen, the Forgejo only schedules it
// for a success status that comes after.
func (f *Forgejo) Merge(number int, head string, whenGreen bool) error {
	return f.request(http.MethodPost, MergePath(number), map[string]any{
		"Do": fastForward, "merge_when_checks_succeed": whenGreen, "delete_branch_after_merge": true,
		"head_commit_id": head,
	}, nil)
}

// Edit gives a pull request another title and text.
func (f *Forgejo) Edit(number int, title, body string) error {
	return f.request(http.MethodPatch, Pulls(number), map[string]string{"title": title, "body": body}, nil)
}

// Close closes a pull request without merging it.
func (f *Forgejo) Close(number int) error {
	return f.request(http.MethodPatch, Pulls(number), map[string]string{"state": "closed"}, nil)
}

// Status is the combined state of a commit's checks.
func (f *Forgejo) Status(commit string) (Status, error) {
	var status Status
	err := f.request(http.MethodGet, "/commits/"+commit+"/status", nil, &status)
	return status, err
}
