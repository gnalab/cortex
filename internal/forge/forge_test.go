// Test of a redirect: refused with a token and named for what it is, followed without one.
package forge_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/forge"
	"cortex/internal/gittest"
)

func TestRedirect(t *testing.T) {
	reached := 0
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached++
		io.WriteString(w, `{"number": 5}`)
	}))
	defer elsewhere.Close()
	status, location := 0, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(status)
	}))
	defer server.Close()

	file := filepath.Join(t.TempDir(), "token")
	gittest.Write(t, file, "a-token\n")
	token, err := forge.ReadToken(file, "forge.token_file")
	if err != nil {
		t.Fatal(err)
	}
	const moved = "owner/weather has moved, and origin still has its old address"
	withPassword := strings.Replace(server.URL, "://", "://me:a-password@", 1)
	for _, c := range []struct {
		name, forgeURL string
		status         int
		// FROM is the address of the request
		location, want string
	}{
		{"another port", server.URL, http.StatusMovedPermanently, elsewhere.URL + "/api/v1/repos/owner/climate",
			"FROM redirects to " + elsewhere.URL + "/api/v1/repos/owner/climate"},
		{"another port, with the method kept", server.URL, http.StatusTemporaryRedirect, elsewhere.URL, "FROM redirects to " + elsewhere.URL},
		{"a login page", server.URL, http.StatusFound, "/user/login?redirect_to=%2F", "FROM redirects to " + server.URL + "/user/login"},
		{"a forge below a path", server.URL, http.StatusMovedPermanently, "/forge/api/v1/repos", "FROM redirects to " + server.URL + "/forge/api/v1/repos"},
		{"the same address, for a cookie", server.URL, http.StatusFound, "?checked=1", "FROM redirects to FROM"},
		{"a password in forge.url", withPassword, http.StatusFound, "/user/login", "FROM redirects to " + server.URL + "/user/login"},
		{"a repo", server.URL, http.StatusMovedPermanently, "/api/v1/repos/owner/climate/pulls", moved},
		{"a repo, on a forge below a path", server.URL + "/forge/", http.StatusTemporaryRedirect, "/forge/api/v1/repos/owner/climate/pulls", moved},
		{"no redirect", server.URL, http.StatusUnauthorized, "/user/login", "the forge refused the token (forge.token_file)"},
	} {
		status, location = c.status, c.location
		forgejo := forge.NewForgejo(c.forgeURL, "owner", "weather", token)
		_, opened := forgejo.Open("forecast-view", "main", "Show five days", "")
		for path, err := range map[string]error{"/pulls": opened, "/pulls/5": forgejo.Edit(5, "Show five days", "")} {
			want := strings.ReplaceAll(c.want, "FROM", server.URL+"/api/v1/repos/owner/weather"+path)
			if err == nil || err.Error() != want {
				t.Errorf("%s: %v, want %s", c.name, err, want)
			}
		}
	}
	if reached > 0 {
		t.Errorf("%d requests with a token were redirected", reached)
	}

	former := forge.GitHubAPI
	forge.GitHubAPI = server.URL
	defer func() { forge.GitHubAPI = former }()
	github, err := forge.NewGitHub(forge.GitHubAddress + "/owner/weather")
	if err != nil {
		t.Fatal(err)
	}
	status, location = http.StatusMovedPermanently, elsewhere.URL
	if pull, err := github.Pull(5); err != nil || pull.Number != 5 {
		t.Errorf("without a token: %+v, %v", pull, err)
	}
}
