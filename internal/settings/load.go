// Reading the user's file and the project's, in the order where the later one wins.
package settings

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"cortex/internal/git"
	"cortex/internal/memory"
)

// FileName is the name of the project's file in its memory.
const FileName = "cortex.toml"

// Error is a mistake in a file of settings, at a line, and its hint if it has one.
type Error struct {
	File string
	Line int
	Text string
	Hint string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return fmt.Sprintf("%s: %s", e.File, e.Text)
	}
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Text)
}

func (e *Error) WayOut() string {
	return e.Hint
}

// UserFile is where the user's settings are.
func UserFile() string {
	folder, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(folder, "cortex", "config.toml")
}

// User returns the built-in settings with the user's file over them, which is enough for what a project can't set.
func User() (Settings, error) {
	settings := Defaults()
	file := UserFile()
	content, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) || file == "" {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	return settings, decodeInto(&settings, content, file, Settings{})
}

// ForRepo returns the settings of a repo: built in, the user's file, and the project's file as saved, with ~ and {repo}
// filled in. It also returns the project's memory.
func ForRepo(repo *git.Repo) (Settings, memory.Memory, error) {
	settings, err := User()
	if err != nil {
		return settings, memory.Memory{}, err
	}
	name, err := repo.Name()
	if err != nil {
		return settings, memory.Memory{}, err
	}
	home, _ := os.UserHomeDir()
	filled := settings
	filled.fill(name, home, repo.Top)
	found, err := memory.Find(string(filled.Memory.Project), repo)
	if err != nil {
		return settings, found, err
	}
	content, revision, err := found.File(FileName, filled.Branches.Dev)
	if err != nil {
		return settings, found, err
	}
	if content != nil {
		file := fmt.Sprintf("%s on %s", filepath.Join(found.Folder, FileName), revision)
		if err := decodeInto(&settings, content, file, project()); err != nil {
			return settings, found, err
		}
	}
	settings.fill(name, home, repo.Top)
	return settings, found, nil
}

// ProjectFile is where ForRepo reads the project's file from, as a path in repo from its top; empty if the memory
// lies in another repo, which a change to repo doesn't reach.
func ProjectFile(found memory.Memory, repo *git.Repo) (string, error) {
	if found.Repo == nil || found.Repo.Top != repo.Top {
		return "", nil
	}
	return found.Path(FileName)
}

// project is the part of Settings that a project's file may set.
func project() any {
	return reflect.New(projectPart(reflect.TypeFor[Settings]())).Elem().Interface()
}

func projectPart(of reflect.Type) reflect.Type {
	var fields []reflect.StructField
	for field := range of.Fields() {
		if field.Tag.Get("project") == "" {
			if field.Type.Kind() != reflect.Struct {
				continue
			}
			field.Type = projectPart(field.Type)
			if field.Type.NumField() == 0 {
				continue
			}
		}
		fields = append(fields, reflect.StructField{Name: field.Name, Type: field.Type, Tag: field.Tag})
	}
	return reflect.StructOf(fields)
}

// decodeInto reads content over settings. A name that isn't a setting is an error, and so is one outside allowed.
func decodeInto(settings *Settings, content []byte, file string, allowed any) error {
	if err := strict(content, new(Settings), file, "is not a setting"); err != nil {
		return err
	}
	if err := strict(content, reflect.New(reflect.TypeOf(allowed)).Interface(), file, "can't be set by a project"); err != nil {
		return err
	}
	return toml.Unmarshal(content, settings)
}

func strict(content []byte, into any, file, unknown string) error {
	err := toml.NewDecoder(bytes.NewReader(content)).DisallowUnknownFields().Decode(into)
	var missing *toml.StrictMissingError
	if errors.As(err, &missing) {
		first := missing.Errors[0]
		line, _ := first.Position()
		return &Error{File: file, Line: line, Text: strings.Join(first.Key(), ".") + " " + unknown}
	}
	var decode *toml.DecodeError
	if errors.As(err, &decode) {
		line, _ := decode.Position()
		mistake := &Error{File: file, Line: line, Text: strings.TrimPrefix(decode.Error(), "toml: ")}
		// the decoder keeps only the text of a mistake that a value's own decoding names
		if strings.HasSuffix(mistake.Text, " for "+depthSetting) {
			mistake.Hint = depthHint
		}
		return mistake
	}
	return err
}

// fill puts the repo's name for {repo} into every value, and turns each Path into an absolute one.
func (s *Settings) fill(repo, home, top string) {
	fillValue(reflect.ValueOf(s).Elem(), repo, home, top)
}

func fillValue(value reflect.Value, repo, home, top string) {
	switch value.Kind() {
	case reflect.Struct:
		for i := range value.NumField() {
			if value.Type().Field(i).IsExported() {
				fillValue(value.Field(i), repo, home, top)
			}
		}
	case reflect.Slice:
		for i := range value.Len() {
			fillValue(value.Index(i), repo, home, top)
		}
	case reflect.String:
		text := strings.ReplaceAll(value.String(), "{repo}", repo)
		if value.Type() == reflect.TypeFor[Path]() && text != "" {
			text = absolute(text, home, top)
		}
		value.SetString(text)
	}
}

func absolute(path, home, top string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		return filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(top, path)
}
