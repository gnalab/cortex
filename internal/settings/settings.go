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

// Path is a setting that names a file or folder: ~ is the home folder, and a relative path starts at the repo's top.
type Path string

// The tag project marks what a project's own file may set; anything else would reach a token, the memory or the branch
// the file is read from.
type Settings struct {
	Session   Session   `toml:"session"`
	Container Container `toml:"container"`
	Memory    Memory    `toml:"memory"`
	Repo      Repo      `toml:"repo" project:"yes"`
	Commit    Commit    `toml:"commit" project:"yes"`
	Branches  Branches  `toml:"branches"`
	Forge     Forge     `toml:"forge"`
	PR        PR        `toml:"pr"`
	Review    Review    `toml:"review"`
	Init      Init      `toml:"init"`
	GitHub    GitHub    `toml:"github"`
}

// Session.TokenFile is the key a session has on the forge, and Fork tells whether it pushes into the fork of the key's
// account instead of the repo.
type Session struct {
	Host      string `toml:"host"`
	TokenFile Path   `toml:"token_file"`
	Fork      bool   `toml:"fork"`
}

// The settings that name a file with a token, as an error names them.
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

type Branches struct {
	Dev  string `toml:"dev"`
	Main string `toml:"main"`
}

type Forge struct {
	URL       string      `toml:"url"`
	Owner     string      `toml:"owner"`
	TokenFile Path        `toml:"token_file"`
	Repo      RepoOnForge `toml:"repo" project:"yes"`
}

// PR.Others is the address of the repo where others open pull requests, on GitHub.
type PR struct {
	Others string `toml:"others"`
}

type GitHub struct {
	TokenFile Path        `toml:"token_file"`
	Repo      RepoOnForge `toml:"repo" project:"yes"`
}

// RepoOnForge is what a repo sets on a forge apart from the layout.
type RepoOnForge struct {
	Topics  []string `toml:"topics"`
	Website string   `toml:"website"`
}

// Review.Command runs the bug search where it is isolated, with the command line to run as its last argument; it isn't
// a project's, since it runs with the owner's rights.
type Review struct {
	Depth   Depth  `toml:"depth" project:"yes"`
	Command string `toml:"command"`
}

// Depth is how thorough Claude's code review is; its cloud variant is paid and never started. It is a struct, since
// the TOML decoder hands a string-typed value to no method and so would accept any.
type Depth struct{ name string }

// Depths are the depths of Claude Code's /code-review that run on the machine.
var Depths = []string{"low", "medium", "high", "xhigh", "max"}

// depthSetting is the setting a depth comes from in a file.
const depthSetting = "review.depth"

// UnmarshalText refuses a depth that isn't one of Depths.
func (d *Depth) UnmarshalText(text []byte) error {
	depth, ok := ParseDepth(string(text))
	*d = depth
	if !ok {
		return DepthProblem(string(text), depthSetting)
	}
	return nil
}

// ParseDepth is a depth, and whether it is one of Depths.
func ParseDepth(text string) (Depth, bool) {
	return Depth{text}, slices.Contains(Depths, text)
}

// DepthProblem is a depth that isn't one of Depths, named by the setting or the option it came from.
func DepthProblem(value, from string) error {
	return output.Problem(fmt.Sprintf("invalid value '%s' for %s", value, from), depthHint)
}

// depthHint names the depths there are.
var depthHint = output.List(Depths, "or")

func (d Depth) String() string {
	return d.name
}

type Init struct {
	Template string `toml:"template"`
	Folder   Path   `toml:"folder"`
	Kind     string `toml:"kind"`
	Public   bool   `toml:"public"`
	License  string `toml:"license"`
}

// Defaults are the built-in settings, which work without any file.
func Defaults() Settings {
	return Settings{
		Memory:   Memory{Shared: claude.SharedMemory, Project: claude.ProjectMemory},
		Repo:     Repo{Check: DefaultCheck, Format: DefaultFormat},
		Commit:   Commit{Form: true},
		Branches: Branches{Dev: "dev", Main: "main"},
		Review:   Review{Depth: Depth{"medium"}},
		Init:     Init{Template: "github:gnalab/.github", Kind: "project"},
	}
}

const (
	DefaultCheck  = "nix flake check --keep-going"
	DefaultFormat = "nix fmt"
	// FlakeFile is what the default commands need in the folder they run in.
	FlakeFile = "flake.nix"
	// FlakeLockFile pins what the flake's checks get.
	FlakeLockFile = "flake.lock"
)

// WithoutFlake tells whether command is a default, which needs a flake, and folder has none.
func WithoutFlake(command, folder string) bool {
	if command != DefaultCheck && command != DefaultFormat {
		return false
	}
	_, err := os.Stat(filepath.Join(folder, FlakeFile))
	return err != nil
}
