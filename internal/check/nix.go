// Reading the output of nix flake check: one result per check, without Nix's progress lines.
package check

import (
	"regexp"
	"strings"
)

var (
	checking = regexp.MustCompile(`^checking derivation checks\.[^.]+\.(.+)\.\.\.$`)
	notBuilt = regexp.MustCompile(`^error: failed to build attribute 'checks\.[^.]+\.([^']+)'`)
	logLine  = regexp.MustCompile(`^\s+> ?(.*)$`)
)

const evaluated = "derivation evaluated to "

// The last line of a failed run with --keep-going, which says nothing of its own.
const summary = "error: some errors were encountered during the evaluation"

type result struct {
	name    string
	failed  bool
	details []string
}

// parseNix returns a result per check in the order Nix evaluated them, and false if the output isn't Nix's.
func parseNix(output string) ([]*result, bool) {
	var results []*result
	byName := map[string]*result{}
	var evaluating, failing *result
	for line := range strings.Lines(output) {
		line = strings.TrimSuffix(line, "\n")
		indented := strings.HasPrefix(line, " ")
		switch {
		case checking.MatchString(line):
			name := checking.FindStringSubmatch(line)[1]
			evaluating, failing = &result{name: name}, nil
			results = append(results, evaluating)
			byName[name] = evaluating
		case strings.HasPrefix(line, evaluated):
			evaluating = nil
		case notBuilt.MatchString(line):
			failing = byName[notBuilt.FindStringSubmatch(line)[1]]
			if failing != nil {
				failing.failed = true
			}
		case strings.HasPrefix(line, "error:") && line != summary && evaluating != nil:
			failing, evaluating = evaluating, nil
			failing.failed = true
		case indented && failing != nil:
			if found := logLine.FindStringSubmatch(line); found != nil {
				failing.details = append(failing.details, found[1])
			} else if message, ok := strings.CutPrefix(strings.TrimSpace(line), "error: "); ok {
				failing.details = []string{message}
			}
		case strings.TrimSpace(line) == "":
		case !indented:
			failing = nil
		}
	}
	return results, len(results) > 0
}
