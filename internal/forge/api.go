// The forge that takes the pull requests: a Forgejo, or GitHub, whose API differs only in what is said here.
// https://forgejo.org/docs/latest/user/api-usage/ and https://docs.github.com/en/rest/pulls/pulls
package forge

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"cortex/internal/git"
)

// where the API of a known host is; a variable, so that a test can point it at a stand-in
var APIs = map[string]string{codebergHost: "https://codeberg.org/api/v1", gitHubHost: "https://api.github.com"}

type API struct {
	client
	key  Key
	repo Location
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

func NewAPI(repo Location, key Key) *API {
	base, known := APIs[repo.Host]
	if !known {
		base = repo.address + "/api/v1"
	}
	headers := map[string]string{tokenHeader: key.authorization(repo.kind)}
	if repo.OnGitHub() {
		maps.Copy(headers, gitHubHeaders)
	}
	return &API{
		client: client{base: base, headers: headers},
		key:    key,
		repo:   repo,
	}
}

func (a *API) Address(fullName string) string {
	return a.repo.address + "/" + escaped(fullName) + ".git"
}

// why a key from git doesn't get a pull request opened or updated; nobody set it for cortex, so it is no error
type Unusable string

func (u Unusable) Error() string { return string(u) }

func (a *API) request(method, path string, body, into any) error {
	err := request(a.client, method, "/repos/"+escaped(a.repo.FullName)+path, body, into)
	if errors.Is(err, errMoved) {
		err = redirected(fmt.Sprintf("%s has moved, and %s still has its old address", a.repo.FullName, git.Remote))
	}
	if err != nil && a.key.fromGit() {
		return Unusable(a.reason(err))
	}
	var refused *StatusError
	if errors.As(err, &refused) && refused.Status == http.StatusUnauthorized {
		return errors.New("the forge refused the token (" + a.key.setting + ")")
	}
	return err
}

func (a *API) reason(err error) string {
	var answered *StatusError
	var elsewhere redirected
	switch {
	case errors.As(err, &elsewhere):
		return elsewhere.Error()
	case !errors.As(err, &answered), answered.Message == "" && answered.Status >= 500:
		return a.repo.Host + " doesn't answer"
	// a repo that the key may not see counts as missing, though git has just reached it
	case answered.Status == http.StatusUnauthorized, answered.Status == http.StatusNotFound:
		return a.repo.Host + " refused the key from git"
	case answered.Message == "":
		return answered.Error()
	}
	return answered.Message
}

const pageSize = 50

func all[T any](a *API, path string, query url.Values) ([]T, error) {
	var entries []T
	size := "limit"
	if a.repo.OnGitHub() {
		size = "per_page"
	}
	query.Set(size, strconv.Itoa(pageSize))
	for number := 1; ; number++ {
		query.Set("page", strconv.Itoa(number))
		var page []T
		// the end is an empty page, not one that isn't full: the forge may give fewer than asked for
		if err := a.request(http.MethodGet, path+"?"+query.Encode(), nil, &page); err != nil || len(page) == 0 {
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

func (a *API) OpenPulls(base, headRepo, branch string) ([]Pull, error) {
	query := url.Values{"state": {"open"}}
	if a.repo.OnGitHub() {
		query.Set("head", withOwner(headRepo, branch))
	}
	pulls, err := all[Pull](a, PullsPath(), query)
	// another repo may have a branch of the same name
	return slices.DeleteFunc(pulls, func(pull Pull) bool {
		return pull.Base.Ref != base || !strings.EqualFold(pull.Head.Repo.FullName, headRepo)
	}), err
}

func (a *API) OwnFork() (string, bool, error) {
	forks, err := all[Repo](a, "/forks", url.Values{})
	for _, fork := range forks {
		// an account that another one let write into its fork is no admin there
		if fork.Permissions.Admin {
			return fork.FullName, true, nil
		}
	}
	return "", false, err
}

func (a *API) Head(headRepo, branch string) string {
	if strings.EqualFold(headRepo, a.repo.FullName) {
		return branch
	}
	return withOwner(headRepo, branch)
}

func withOwner(repo, branch string) string {
	owner, _, _ := strings.Cut(repo, "/")
	return owner + ":" + branch
}

func (a *API) Open(head, base, title, body string) (Pull, error) {
	var pull Pull
	err := a.request(http.MethodPost, PullsPath(), map[string]string{
		"head": head, "base": base, "title": title, "body": body,
	}, &pull)
	return pull, err
}

func (a *API) Edit(number int, title, body string) error {
	return a.request(http.MethodPatch, PullsPath(number), map[string]string{"title": title, "body": body}, nil)
}
