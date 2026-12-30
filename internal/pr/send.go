// The branch on its way out: its push, the local branch that follows, and its pull request.
package pr

import (
	"fmt"
	"strings"

	"cortex/internal/git"
	"cortex/internal/way"
)

// nil if no local branch has to move
func (m *proposing) follow(s *sending, commit string) (*way.Follow, error) {
	if s.local == "" || s.local == commit {
		return nil, nil
	}
	return m.Following(s.branch, s.local, commit)
}

func (m *proposing) nothingNew(s *sending) bool {
	return s.outgoing == s.remoteCommit && (m.forgejo == nil || s.open != nil && s.words == openMessage(s.open))
}

func (m *proposing) action(s *sending) string {
	switch {
	case m.forgejo == nil:
		return "push to " + m.pushPlace.name + "/" + s.branch
	case s.open != nil:
		return fmt.Sprintf("update pull request #%d", s.open.Number)
	}
	return "open a pull request into " + m.target
}

func capitalized(phrase string) string {
	return strings.ToUpper(phrase[:1]) + phrase[1:]
}

func (m *proposing) requestShown(s *sending) []string {
	switch {
	case m.forgejo == nil:
		return nil
	case s.open != nil:
		return []string{fmt.Sprintf("then pull request #%d updated", s.open.Number)}
	}
	return []string{"then a pull request into " + m.target}
}

// prints why, which a dry run calls it for
func (m *proposing) skipsRequest() bool {
	if m.forgejo == nil {
		m.P.Skipped(Name, m.noForge)
	}
	return m.forgejo == nil
}

func (s *sending) lease(expected string) []string {
	// such a branch replaces nothing, so git itself refuses the push if the forge has something newer
	if s.asIs {
		return nil
	}
	// an address has no remote-tracking branch, so the commit is always named
	return []string{"--force-with-lease=" + s.branch + ":" + expected}
}

func (m *proposing) pushShown(s *sending) string {
	arguments := []string{"push"}
	if s.remoteCommit != "" {
		arguments = append(arguments, s.lease(git.Short(s.remoteCommit))...)
	}
	what := s.branch
	if s.theirs != "" {
		// no local branch has the merge
		what = "HEAD:refs/heads/" + s.branch
	}
	return git.Shown(append(arguments, m.pushPlace.at, what)...)
}

func (m *proposing) send(s *sending) error {
	// the local branch may have moved while cortex waited for an answer
	follow, err := m.follow(s, s.outgoing)
	if err != nil {
		return err
	}
	pushed := s.outgoing != s.remoteCommit
	if pushed {
		// without a commit after the colon, the branch must not be there yet
		push := append([]string{"push", "--no-follow-tags"}, s.lease(s.remoteCommit)...)
		if _, err := m.pushPlace.git.Git(append(push, m.pushPlace.at, s.outgoing+":refs/heads/"+s.branch)...); err != nil {
			return err
		}
		detail, err := m.pushDetail(s)
		if err != nil {
			return err
		}
		m.P.Ok(pushStep, detail)
	} else {
		m.P.Skipped(pushStep, "already up to date")
	}
	if follow != nil {
		if err := follow.Run(); err != nil {
			return err
		}
	}
	return m.pullRequest(s, pushed)
}

func (m *proposing) pushDetail(s *sending) (string, error) {
	detail := s.branch
	if m.pushPlace.name != git.Remote {
		detail = m.pushPlace.name + " " + detail
	}
	if m.session {
		return detail, nil
	}
	unsigned, err := m.hasUnsigned(s.outgoing)
	if unsigned {
		return detail + ", not signed", err
	}
	return detail + ", signed", err
}

func (m *proposing) pullRequest(s *sending, pushed bool) error {
	if m.skipsRequest() {
		return nil
	}
	if s.open == nil {
		pull, err := m.forgejo.Open(m.forgejo.Head(m.pushPlace.fullName, s.branch), m.target, s.words.title, s.words.text)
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
