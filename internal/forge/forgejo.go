// The Forgejo that takes the pull requests into main: open one, have it merged once the check is green, and read its
// state. https://forgejo.org/docs/latest/user/api-usage/
package forge

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Wait is how long cortex waits for the merge, how often it looks, and how long a green check may stand without the
// merge before cortex merges itself; a test shortens them.
var Wait = struct{ Limit, Poll, Grace time.Duration }{30 * time.Minute, 5 * time.Second, 10 * time.Second}

// fastForward is the only way of merging that keeps the commit cortex made.
const fastForward = "fast-forward-only"

// Forgejo is one repo on the Forgejo, with the token that may open and merge its pull requests.
type Forgejo struct {
	client
	repo string
}

// Pull is a pull request on the Forgejo, as far as cortex review needs it.
type Pull struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	Head   struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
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

// NewForgejo is the repo on the Forgejo at address, of owner, with the token in tokenFile.
func NewForgejo(address, owner, tokenFile, repo string) (*Forgejo, error) {
	if owner == "" || tokenFile == "" {
		return nil, errors.New("forge.url needs forge.owner and forge.token_file")
	}
	token, err := os.ReadFile(tokenFile)
	if err != nil || strings.TrimSpace(string(token)) == "" {
		return nil, errors.New("no token in " + tokenFile + " (forge.token_file)")
	}
	return &Forgejo{
		client: client{base: strings.TrimSuffix(address, "/") + "/api/v1", headers: map[string]string{
			"Authorization": "token " + strings.TrimSpace(string(token)),
		}},
		repo: "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo),
	}, nil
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

// OpenPulls are the open pull requests into base whose branch starts with prefix.
func (f *Forgejo) OpenPulls(base, prefix string) ([]Pull, error) {
	var pulls []Pull
	if err := request(f.client, http.MethodGet, f.repo+Pulls()+"?state=open&limit=50", nil, &pulls); err != nil {
		return nil, err
	}
	var found []Pull
	for _, pull := range pulls {
		if pull.Base.Ref == base && strings.HasPrefix(pull.Head.Ref, prefix) {
			found = append(found, pull)
		}
	}
	return found, nil
}

// Open opens a pull request of head into base.
func (f *Forgejo) Open(head, base, title, body string) (Pull, error) {
	var pull Pull
	err := request(f.client, http.MethodPost, f.repo+Pulls(), map[string]string{
		"head": head, "base": base, "title": title, "body": body,
	}, &pull)
	return pull, err
}

// Read is a pull request's current state.
func (f *Forgejo) Read(number int) (Pull, error) {
	var pull Pull
	err := request(f.client, http.MethodGet, f.repo+Pulls(number), nil, &pull)
	return pull, err
}

// Merge merges a pull request fast-forward only and deletes its branch; with whenGreen, the Forgejo only schedules it
// for a success status that comes after.
func (f *Forgejo) Merge(number int, head string, whenGreen bool) error {
	return request(f.client, http.MethodPost, f.repo+MergePath(number), map[string]any{
		"Do": fastForward, "merge_when_checks_succeed": whenGreen, "delete_branch_after_merge": true,
		"head_commit_id": head,
	}, nil)
}

// Close closes a pull request without merging it.
func (f *Forgejo) Close(number int) error {
	return request(f.client, http.MethodPatch, f.repo+Pulls(number), map[string]string{"state": "closed"}, nil)
}

// Status is the combined state of a commit's checks.
func (f *Forgejo) Status(commit string) (Status, error) {
	var status Status
	err := request(f.client, http.MethodGet, f.repo+"/commits/"+commit+"/status", nil, &status)
	return status, err
}
