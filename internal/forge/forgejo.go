// The Forgejo that takes the pull requests. https://forgejo.org/docs/latest/user/api-usage/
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

	"cortex/internal/git"
)

// errors name the setting instead of the key
type Token struct{ key, setting string }

func ReadToken(file, setting string) (Token, error) {
	text, err := os.ReadFile(file)
	key := strings.TrimSpace(string(text))
	if err != nil || key == "" {
		return Token{}, errors.New("no token in " + file + " (" + setting + ")")
	}
	return Token{key: key, setting: setting}, nil
}

func (t Token) SignedIn(repo *git.Repo, address string) *git.Repo {
	return repo.WithPassword(Origin(address), t.key)
}

type Forgejo struct {
	client
	address  string
	token    Token
	fullName string
}

type Pull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	URL    string `json:"html_url"`
	State  string `json:"state"`
	Head   struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
		// the fork, if the branch lies in one
		Repo Repo `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

type Repo struct {
	FullName string `json:"full_name"`
	// what the token's account may do there
	Permissions struct {
		Admin bool `json:"admin"`
	} `json:"permissions"`
}

func NewForgejo(address, owner, repo string, token Token) *Forgejo {
	address = strings.TrimSuffix(address, "/")
	return &Forgejo{
		client:   client{base: address + "/api/v1", headers: map[string]string{tokenHeader: "token " + token.key}},
		address:  address,
		token:    token,
		fullName: owner + "/" + repo,
	}
}

func (f *Forgejo) FullName() string {
	return f.fullName
}

func (f *Forgejo) Address(fullName string) string {
	return f.address + "/" + escaped(fullName) + ".git"
}

func escaped(fullName string) string {
	owner, repo, _ := strings.Cut(fullName, "/")
	return url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

func (f *Forgejo) request(method, path string, body, into any) error {
	err := request(f.client, method, "/repos/"+escaped(f.fullName)+path, body, into)
	if errors.Is(err, errMoved) {
		return fmt.Errorf("%s has moved, and %s still has its old address", f.fullName, git.Remote)
	}
	var refused *StatusError
	if errors.As(err, &refused) && refused.Status == http.StatusUnauthorized {
		return errors.New("the forge refused the token (" + f.token.setting + ")")
	}
	return err
}

const pageSize = 50

func all[T any](f *Forgejo, path string, query url.Values) ([]T, error) {
	var entries []T
	query.Set("limit", strconv.Itoa(pageSize))
	for number := 1; ; number++ {
		query.Set("page", strconv.Itoa(number))
		var page []T
		// the end is an empty page, not one that isn't full: the Forgejo may give fewer than asked for
		if err := f.request(http.MethodGet, path+"?"+query.Encode(), nil, &page); err != nil || len(page) == 0 {
			return entries, err
		}
		entries = append(entries, page...)
	}
}

func PullsPath(number ...int) string {
	if len(number) == 0 {
		return "/pulls"
	}
	return fmt.Sprintf("/pulls/%d", number[0])
}

func (f *Forgejo) OpenPulls(base, headRepo string) ([]Pull, error) {
	pulls, err := all[Pull](f, PullsPath(), url.Values{"state": {"open"}})
	// another repo may have a branch of the same name
	return slices.DeleteFunc(pulls, func(pull Pull) bool {
		return pull.Base.Ref != base || !strings.EqualFold(pull.Head.Repo.FullName, headRepo)
	}), err
}

func (f *Forgejo) OwnFork() (string, bool, error) {
	forks, err := all[Repo](f, "/forks", url.Values{})
	for _, fork := range forks {
		// an account that another one let write into its fork is no admin there
		if fork.Permissions.Admin {
			return fork.FullName, true, nil
		}
	}
	return "", false, err
}

func (f *Forgejo) Head(headRepo, branch string) string {
	if strings.EqualFold(headRepo, f.fullName) {
		return branch
	}
	owner, _, _ := strings.Cut(headRepo, "/")
	return owner + ":" + branch
}

func (f *Forgejo) Open(head, base, title, body string) (Pull, error) {
	var pull Pull
	err := f.request(http.MethodPost, PullsPath(), map[string]string{
		"head": head, "base": base, "title": title, "body": body,
	}, &pull)
	return pull, err
}

func (f *Forgejo) Edit(number int, title, body string) error {
	return f.request(http.MethodPatch, PullsPath(number), map[string]string{"title": title, "body": body}, nil)
}
