// Package settings holds cortex's settings, their defaults, and the files they are read from.
package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"cortex/internal/claude"
	"cortex/internal/output"
)

// ~ is the home folder, and a relative path starts at the repo's top
type Path string

// The tag project marks what a project's own file may set; anything else would reach a token, the memory or the forge.
type Settings struct {
	Session   Session   `toml:"session"`
	Container Container `toml:"container"`
	Memory    Memory    `toml:"memory"`
	Repo      Repo      `toml:"repo" project:"yes"`
	Commit    Commit    `toml:"commit" project:"yes"`
	Forge     Forge     `toml:"forge"`
	PR        PR        `toml:"pr"`
	Review    Review    `toml:"review"`
}

type Session struct {
	Host      string `toml:"host"`
	TokenFile Path   `toml:"token_file"`
	// pushes into the fork of the token's account instead of the repo
	Fork bool `toml:"fork"`
}

const (
	ForgeToken   = "forge.token_file"
	SessionToken = "session.token_file"
)

type Container struct {
	ExtraMounts   []Path   `toml:"extra_mounts" project:"yes"`
	ExtraPackages []string `toml:"extra_packages" project:"yes"`
	EnvFile       Path     `toml:"env_file"`
}

type Memory struct {
	Shared        Path   `toml:"shared"`
	Project       Path   `toml:"project"`
	StatusCommand string `toml:"status_command"`
}

type Repo struct {
	Check  string `toml:"check"`
	Format string `toml:"format"`
}

type Commit struct {
	Form  bool `toml:"form"`
	Plain bool `toml:"plain"`
}

type Forge struct {
	URL       string `toml:"url"`
	TokenFile Path   `toml:"token_file"`
}

type PR struct {
	// the repo on GitHub where others open pull requests
	Others string `toml:"others"`
}

type Review struct {
	Depth Depth `toml:"depth" project:"yes"`
	// gets the command line to run as its last argument; no project sets it, since it runs with the owner's rights
	Command string `toml:"command"`
}

// a struct, since the TOML decoder hands a value of a string type to no method and so would accept any
type Depth struct{ name string }

// the cloud variant, ultra, is paid and never started
var Depths = []string{"low", "medium", "high", "xhigh", "max"}

const depthSetting = "review.depth"

func (d *Depth) UnmarshalText(text []byte) error {
	depth, ok := ParseDepth(string(text))
	*d = depth
	if !ok {
		return DepthProblem(string(text), depthSetting)
	}
	return nil
}

func ParseDepth(text string) (Depth, bool) {
	return Depth{text}, slices.Contains(Depths, text)
}

func DepthProblem(value, from string) error {
	return output.Problem(fmt.Sprintf("invalid value '%s' for %s", value, from), depthHint)
}

var depthHint = output.List(Depths, "or")

func (d Depth) String() string {
	return d.name
}

func Defaults() Settings {
	return Settings{
		Memory: Memory{Shared: claude.SharedMemory, Project: claude.ProjectMemory},
		Repo:   Repo{Check: DefaultCheck, Format: DefaultFormat},
		Review: Review{Depth: Depth{"medium"}},
	}
}

const (
	DefaultCheck  = "nix flake check --keep-going"
	DefaultFormat = "nix fmt"
	FlakeFile     = "flake.nix"
	FlakeLockFile = "flake.lock"
)

func WithoutFlake(command, folder string) bool {
	// only the default commands need a flake
	if command != DefaultCheck && command != DefaultFormat {
		return false
	}
	_, err := os.Stat(filepath.Join(folder, FlakeFile))
	return err != nil
}
