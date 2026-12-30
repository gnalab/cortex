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
	"cortex/internal/output"
)

const FileName = "cortex.toml"

type Error struct {
	File string
	Line int
	// the branch or the pull request that a project's file is from; empty for the user's
	On   string
	Text string
	Hint string
}

func (e *Error) Error() string {
	where := e.File
	if e.Line > 0 {
		where += fmt.Sprintf(":%d", e.Line)
	}
	if e.On != "" {
		where += " on " + e.On
	}
	return where + ": " + e.Text
}

func (e *Error) WayOut() string {
	return e.Hint
}

// for a command that goes on with the user's settings, which ForRepo returns with the mistake
func ProjectMistake(err error) (*Error, error) {
	var mistake *Error
	if errors.As(err, &mistake) && mistake.On != "" {
		return mistake, nil
	}
	return nil, err
}

func (e *Error) Warn(p *output.Printer) {
	p.Warning(e.Error(), "the project's settings don't count")
}

func UserFile() string {
	folder, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(folder, "cortex", "config.toml")
}

func ForUser(repo *git.Repo) (Settings, error) {
	settings := Defaults()
	file := UserFile()
	content, err := os.ReadFile(file)
	// a file that isn't there is an empty one
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return settings, err
	}
	if err := decodeInto(&settings, content, Error{File: file}, Settings{}); err != nil {
		return settings, err
	}
	err = settings.resolveValues(repo)
	return settings, err
}

// with a mistake in the project's file, the settings are those of ForUser; it goes by what the last fetch brought
func ForRepo(repo *git.Repo) (Settings, memory.Memory, error) {
	return AsPushed(repo, repo.DefaultBranch())
}

// for a caller that has just fetched branch, the remote's default one
func AsPushed(repo *git.Repo, branch string) (Settings, memory.Memory, error) {
	settings, err := ForUser(repo)
	if err != nil {
		return settings, memory.Memory{}, err
	}
	found, err := memory.Find(string(settings.Memory.Project), repo)
	if err != nil {
		return settings, found, err
	}
	if found.Repo != nil && !found.SavedIn(repo) {
		branch = found.Repo.DefaultBranch()
	}
	content, revision, err := found.File(FileName, branch)
	if err != nil || content == nil {
		return settings, found, err
	}
	file, err := ProjectFile(found, repo)
	if err != nil {
		return settings, found, err
	}
	if file == "" {
		file = filepath.Join(found.Folder, FileName)
	}
	if err := decodeInto(&settings, content, Error{File: file, On: git.ShortName(revision)}, settableByProject()); err != nil {
		return settings, found, err
	}
	err = settings.resolveValues(repo)
	return settings, found, err
}

// empty if the memory lies in another repo, which a change to repo doesn't reach
func ProjectFile(found memory.Memory, repo *git.Repo) (string, error) {
	if !found.SavedIn(repo) {
		return "", nil
	}
	return found.PathInRepo(FileName)
}

// file is that of ProjectFile, and name is what an error calls the revision
func CheckProject(repo *git.Repo, file, revision, name string) error {
	if file == "" {
		return nil
	}
	_, err := projectAt(repo, file, revision, name)
	return err
}

func projectAt(repo *git.Repo, file, revision, name string) (Settings, error) {
	var settings Settings
	content, found, err := repo.File(revision, file)
	if err == nil && found {
		err = decodeInto(&settings, content, Error{File: file, On: name}, settableByProject())
	}
	return settings, err
}

func settableByProject() any {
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

func decodeInto(settings *Settings, content []byte, place Error, allowed any) error {
	if err := strict(content, new(Settings), place, "is not a setting"); err != nil {
		return err
	}
	if err := strict(content, reflect.New(reflect.TypeOf(allowed)).Interface(), place, "can't be set by a project"); err != nil {
		return err
	}
	return toml.Unmarshal(content, settings)
}

func strict(content []byte, into any, mistake Error, unknown string) error {
	err := toml.NewDecoder(bytes.NewReader(content)).DisallowUnknownFields().Decode(into)
	if err == nil {
		return nil
	}
	var missing *toml.StrictMissingError
	var decode *toml.DecodeError
	switch {
	case errors.As(err, &missing):
		first := missing.Errors[0]
		mistake.Line, _ = first.Position()
		mistake.Text = strings.Join(first.Key(), ".") + " " + unknown
	case errors.As(err, &decode):
		mistake.Line, _ = decode.Position()
		mistake.Text = strings.TrimPrefix(decode.Error(), "toml: ")
	default:
		// a value that isn't a string comes back as the value's own decoding put it, without a line
		mistake.Text = err.Error()
	}
	// the decoder keeps only the text of a mistake that a value's own decoding names
	if strings.HasSuffix(mistake.Text, " for "+depthSetting) {
		mistake.Hint = depthHint
	}
	return &mistake
}

// it runs twice, so what is resolved already has to stay as it is
func (s *Settings) resolveValues(repo *git.Repo) error {
	name, err := repo.Name()
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	resolveValue(reflect.ValueOf(s).Elem(), name, home, repo.Top)
	return nil
}

func resolveValue(value reflect.Value, repo, home, top string) {
	switch value.Kind() {
	case reflect.Struct:
		for i := range value.NumField() {
			if value.Type().Field(i).IsExported() {
				resolveValue(value.Field(i), repo, home, top)
			}
		}
	case reflect.Slice:
		for i := range value.Len() {
			resolveValue(value.Index(i), repo, home, top)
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
