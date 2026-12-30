// The key for a forge: from the file that a setting names, or from git, which has it from a helper of the user's.
package forge

import (
	"encoding/base64"
	"errors"
	"os"
	"strings"

	"cortex/internal/git"
)

type Key struct {
	user, secret string
	// errors name it instead of the key; "" for one from git
	setting string
}

func ReadToken(file, setting string) (Key, error) {
	text, err := os.ReadFile(file)
	secret := strings.TrimSpace(string(text))
	if err != nil || secret == "" {
		return Key{}, errors.New("no token in " + file + " (" + setting + ")")
	}
	return Key{secret: secret, setting: setting}, nil
}

// address is the repo's as git has it; false if git has no key
func KeyFromGit(repo *git.Repo, at Location, address string) (Key, bool) {
	// a user name in it tells a helper with two accounts which one; over SSH everybody is git
	if !strings.HasPrefix(address, "https://") {
		address = at.page() + ".git"
	}
	user, password, found := repo.Credential(address)
	return Key{user: user, secret: password}, found
}

func (k Key) fromGit() bool {
	return k.setting == ""
}

func (k Key) authorization(at kind) string {
	if at == gitHub {
		return "Bearer " + k.secret
	}
	if k.fromGit() {
		// it may be a password, which the other form doesn't take
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(k.user+":"+k.secret))
	}
	return "token " + k.secret
}

func (k Key) SignedIn(repo *git.Repo, address string) *git.Repo {
	return repo.WithPassword(Origin(address), k.secret)
}
