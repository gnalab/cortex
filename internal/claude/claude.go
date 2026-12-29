// Package claude holds what only holds for Claude: where its memory lies by default and which files it reads.
package claude

import (
	"slices"
	"strings"
)

const (
	SharedMemory  = "~/.claude"
	ProjectMemory = ".claude"
	// Exchange is the folder in a project's memory for files between the owner and a session, for one session only.
	Exchange = "exchange"
)

var instructionFiles = []string{"AGENTS.md", "CLAUDE.md"}

// IsInstructionFile tells whether a path from the repo's top is one Claude reads its instructions or memory from, the
// folder .claude itself included, which may be a link; a vendored library's AGENTS.md further down is not.
func IsInstructionFile(path string) bool {
	return slices.Contains(instructionFiles, path) || path == ProjectMemory || strings.HasPrefix(path, ProjectMemory+"/")
}
