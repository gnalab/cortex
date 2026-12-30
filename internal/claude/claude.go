// Package claude is everything that is specific to Claude.
package claude

import (
	"slices"
	"strings"
)

const (
	SharedMemory  = "~/.claude"
	ProjectMemory = ".claude"
	Exchange      = "exchange"
)

var instructionFiles = []string{"AGENTS.md", "CLAUDE.md"}

func IsInstructionFile(path string) bool {
	// only at the top, since a vendored library brings an AGENTS.md of its own; .claude itself may be a link
	return slices.Contains(instructionFiles, path) || path == ProjectMemory || strings.HasPrefix(path, ProjectMemory+"/")
}
