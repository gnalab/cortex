// The branch on its way out: what it is asked about, its push, the local branch that follows, and its pull request.
package pr

import (
	"fmt"
	"strings"

	"cortex/internal/git"
	"cortex/internal/way"
)

// follow is how the local branch comes along to commit; nil if there is none, or if it is there.
func (m *proposing) follow(s *sending, commit string) (*way.Follow, error) {
	if s.local == "" || s.local == commit {
		return nil, nil
	}
	return m.Following(s.branch, s.local, commit)
}

// nothingNew tells whether the forge has the branch as it goes out, with its pull request and the same words.
func (m *proposing) nothingNew(s *sending) bool {
	return s.commit == s.there && (m.forgejo == nil || s.open != nil && s.words == openMessage(s.open))
}

// action is what the question asks about, and a dry run ends with, as a phrase.
func (m *proposing) action(s *sending) string {
	switch {
	case m.forgejo == nil:
		return "push to " + m.to.name + "/" + s.branch
	case s.open != nil:
		return fmt.Sprintf("update pull request #%d", s.open.Number)
	}
	return "open a pull request into " + m.target
}

// capitalized is a phrase as the start of a sentence.
func capitalized(phrase string) string {
	return strings.ToUpper(phrase[:1]) + phrase[1:]
}

// request is what the forge is asked for, in words, as a dry run lists it.
func (m *proposing) request(s *sending) []string {
	switch {
	case m.forgejo == nil:
		return nil
	case s.open != nil:
		return []string{fmt.Sprintf("then pull request #%d updated", s.open.Number)}
	}
	return []string{"then a pull request into " + m.target}
}

// noRequest tells whether there is no forge to ask for a pull request, and then says why.
func (m *proposing) noRequest() bool {
	if m.forgejo == nil {
		m.P.Skipped(Name, m.noForge)
	}
	return m.forgejo == nil
}

// lease is the option that lets a push replace the branch only at the commit it is expected to have. An address has no
// remote-tracking branch, so the commit is always named. A branch that goes out as it is replaces nothing, so git
// itself refuses the push if there is something newer.
func (s *sending) lease(expected string) []string {
	if s.asIs {
		return nil
	}
	return []string{"--force-with-lease=" + s.branch + ":" + expected}
}

// pushShown is the push as one would type it after the rebase, or after the merge, which no branch has.
func (m *proposing) pushShown(s *sending) string {
	arguments := []string{"push"}
	if s.there != "" {
		arguments = append(arguments, s.lease(git.Short(s.there))...)
	}
	what := s.branch
	if s.theirs != "" {
		what = "HEAD:refs/heads/" + s.branch
	}
	return git.Shown(append(arguments, m.to.at, what)...)
}

// send pushes the branch, has the local one follow, and opens or updates the pull request.
func (m *proposing) send(s *sending) error {
	// the local branch may have moved while cortex waited for an answer
	follow, err := m.follow(s, s.commit)
	if err != nil {
		return err
	}
	pushed := s.commit != s.there
	if pushed {
		// without a commit after the colon, the branch must not be there yet
		push := append([]string{"push", "--no-follow-tags"}, s.lease(s.there)...)
		if _, err := m.to.git.Git(append(push, m.to.at, s.commit+":refs/heads/"+s.branch)...); err != nil {
			return err
		}
		detail, err := m.sent(s)
		if err != nil {
			return err
		}
		m.P.Ok(way.PushStep, detail)
	} else {
		m.P.Skipped(way.PushStep, "already up to date")
	}
	if follow != nil {
		if err := follow.Run(); err != nil {
			return err
		}
	}
	return m.pullRequest(s, pushed)
}

// sent names what was pushed: the branch, with the fork it went into, and outside a session whether it is signed.
func (m *proposing) sent(s *sending) (string, error) {
	detail := s.branch
	if m.to.name != way.Remote {
		detail = m.to.name + " " + detail
	}
	if m.session {
		return detail, nil
	}
	unsigned, err := m.unsigned(s.commit)
	if unsigned {
		return detail + ", not signed", err
	}
	return detail + ", signed", err
}

// pullRequest opens the pull request, or gives the open one its words where they changed.
func (m *proposing) pullRequest(s *sending, pushed bool) error {
	if m.noRequest() {
		return nil
	}
	if s.open == nil {
		pull, err := m.forgejo.Open(m.forgejo.Head(m.to.repo, s.branch), m.target, s.words.title, s.words.text)
		if err != nil {
			return err
		}
		m.P.Ok(Name, pull.URL)
		return nil
	}
	state := "unchanged"
	if pushed {
		state = "updated"
	}
	if s.words != openMessage(s.open) {
		if err := m.forgejo.Edit(s.open.Number, s.words.title, s.words.text); err != nil {
			return err
		}
		state = "updated"
	}
	m.P.Ok(Name, s.open.URL+", "+state)
	return nil
}
