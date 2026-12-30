// Package output prints cortex's results, plans, questions and errors, in one form for every command.
package output

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/internal/process"
)

const (
	stateWidth   = 8
	whatWidth    = 9
	timeEnd      = 58
	detailColumn = stateWidth + whatWidth
)

const (
	lineIndent   = 2
	detailIndent = 4
)

const aborted = "Aborted."

// also in a wider terminal, or without one
const maxWidth = 100

const pairGap = 3

const (
	ok      = "ok"
	failed  = "failed"
	skipped = "skipped"
	running = "..."
)

const (
	errorPrefix   = "error: "
	hintPrefix    = "hint:  "
	usagePrefix   = "usage: "
	warningPrefix = "warning: "
)

// the terminal's own colors, which every theme makes readable
const (
	bold   = "1"
	faint  = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
	blue   = "34"
)

var stateColors = map[string]string{ok: green, failed: red, running: yellow}

// a line of another kind starts after an empty line
type kind int

const (
	none kind = iota
	head
	results
	lines
	program
	diff
	commands
	texts
	messages
	question
)

type Printer struct {
	Out, Err io.Writer
	In       *bufio.Reader
	// false with NO_COLOR as well
	Terminal bool
	// 0 without a terminal
	Width     int
	Asks      bool
	Home      string
	failed    int
	wrongCall bool
	last      kind
	lineOpen  bool
	mutex     sync.Mutex
	step      *Step
	// nil outside of tests
	clock func() time.Time
	// visible lets them through
	links sync.Map
}

func (p *Printer) now() time.Time {
	if p.clock == nil {
		return time.Now()
	}
	return p.clock()
}

// https://no-color.org
func New() *Printer {
	home, _ := os.UserHomeDir()
	p := &Printer{Out: os.Stdout, Err: os.Stderr, In: bufio.NewReader(os.Stdin), Home: home,
		Terminal: isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == "", Width: terminalWidth(os.Stdout),
		Asks: isTerminal(os.Stdin)}
	process.OnInterrupt(p.interrupted)
	return p
}

func (p *Printer) interrupted() {
	// the lock stays taken until cortex ends
	p.mutex.Lock()
	// what comes after cortex starts on a new line
	if p.lineOpen || p.step != nil && p.Terminal {
		fmt.Fprint(p.Out, "\n")
	}
	p.step = nil
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (p *Printer) width() int {
	if p.Width > 0 && p.Width < maxWidth {
		return p.Width
	}
	return maxWidth
}

func (p *Printer) Head(repo, about string, below ...string) {
	p.write(head, false, p.color(bold, repo)+"  "+p.visible(about)+"\n")
	for _, line := range below {
		p.indented(head, lineIndent, "", p.visible(line), true)
	}
}

func (p *Printer) Ok(what, detail string) {
	p.row(ok, what, detail, "")
}

func (p *Printer) Failed(what, detail string, reasons ...string) {
	p.failed++
	p.row(failed, what, detail, "")
	for _, reason := range reasons {
		p.Line(reason)
	}
}

func (p *Printer) Skipped(what, detail string) {
	p.row(skipped, what, detail, "")
}

func (p *Printer) OkAt(what, detail string) {
	p.wholeRow(ok, what, detail)
}

func (p *Printer) SkippedAt(what, detail, reason string) {
	p.wholeRow(skipped, what, detail)
	p.row("", "", reason, "")
}

// detail passes the edge instead of wrapping, since it holds an address, and a part of one opens nothing
func (p *Printer) wholeRow(state, what, detail string) {
	p.write(results, false, p.rowStart(state, what)+p.visible(detail)+"\n")
}

func (p *Printer) row(state, what, detail, took string) {
	p.write(results, false, strings.Join(p.rowLines(state, what, detail, took), "\n")+"\n")
}

func (p *Printer) rowLines(state, what, detail, took string) []string {
	room := p.width() - detailColumn
	if took != "" {
		room -= len(took) + 2
	}
	parts := wrap(p.visible(detail), max(room, 1), true)
	start := p.rowStart(state, what)
	var rows []string
	for i, part := range parts {
		if i == 0 {
			rows = append(rows, start+part)
		} else {
			rows = append(rows, strings.Repeat(" ", detailColumn)+part)
		}
	}
	last := len(rows) - 1
	if took != "" {
		end := min(timeEnd, p.width())
		rows[last] += strings.Repeat(" ", max(2, end-measure(rows[last])-len(took))) + took
	}
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return rows
}

func (p *Printer) rowStart(state, what string) string {
	return p.color(stateColors[state], pad(state, stateWidth)) + pad(p.visible(what), whatWidth)
}

func pad(text string, width int) string {
	if length := measure(text); length < width {
		return text + strings.Repeat(" ", width-length)
	}
	return text + " "
}

func (p *Printer) Line(text string) {
	p.indented(lines, lineIndent, "", p.visible(text), true)
}

func (p *Printer) Detail(text string) {
	p.indented(lines, detailIndent, faint, p.visible(text), true)
}

func (p *Printer) indented(of kind, indent int, code, text string, byWords bool) {
	p.indentedAfter(of, false, indent, "", code, text, byWords)
}

func (p *Printer) indentedAfter(of kind, opens bool, indent int, marker, code, text string, byWords bool) {
	if text == "" && marker == "" {
		p.write(of, opens, "\n")
		return
	}
	var out strings.Builder
	for _, part := range wrap(text, max(p.width()-indent-len(marker), 1), byWords) {
		out.WriteString(strings.Repeat(" ", indent) + p.color(code, marker+part) + "\n")
	}
	p.write(of, opens, out.String())
}

func (p *Printer) Pairs(pairs [][2]string) {
	widest := 0
	for _, pair := range pairs {
		widest = max(widest, measure(p.visible(pair[0])))
	}
	for _, pair := range pairs {
		start := pad(p.visible(pair[0]), widest+pairGap)
		p.indented(lines, lineIndent, "", start+cut(p.visible(pair[1]), p.width()-lineIndent-widest-pairGap),
			false)
	}
}

func (p *Printer) Command(text string) {
	p.write(commands, false, p.commandLines(strings.Repeat(" ", lineIndent), text, ""))
}

// a backslash keeps a wrapped command one for the shell, so it never wraps in quotes; a word too wide passes the edge
func (p *Printer) commandLines(prefix, command, code string) string {
	const goesOn = " \\"
	words := strings.Split(holdQuoted(p.visible(command)), " ")
	for i, word := range words {
		// the shell knows ~ only at the start of a word, and not in quotes
		if below, found := strings.CutPrefix(word, p.Home+"/"); found && p.Home != "" {
			words[i] = "~/" + below
		}
	}
	indent := measure(prefix)
	parts := []string{strings.Join(words, " ")}
	if measure(parts[0]) > p.width()-indent {
		parts = fill(words, p.width()-indent-len(goesOn))
	}
	var out strings.Builder
	for i, part := range parts {
		if i < len(parts)-1 {
			part += goesOn
		}
		if i > 0 {
			prefix = strings.Repeat(" ", indent)
		}
		out.WriteString(prefix + p.color(code, strings.ReplaceAll(part, heldSpace, " ")) + "\n")
	}
	return out.String()
}

// a space that a line doesn't wrap at
const heldSpace = "\x00"

func holdQuoted(command string) string {
	var held strings.Builder
	var quote rune
	escaped := false
	for _, letter := range command {
		switch {
		case letter == ' ' && (quote != 0 || escaped):
			held.WriteString(heldSpace)
			escaped = false
			continue
		case escaped:
		case quote == 0 && (letter == '\'' || letter == '"'):
			quote = letter
		case letter == quote:
			quote = 0
		}
		escaped = letter == '\\' && quote != '\'' && !escaped
		held.WriteRune(letter)
	}
	return held.String()
}

func (p *Printer) Text(text string) {
	p.indented(texts, 0, "", p.visible(text), true)
}

func (p *Printer) Raw(text string) {
	for _, line := range Lines(text) {
		p.indented(program, lineIndent, faint, p.visible(line), false)
	}
}

func (p *Printer) Warning(text string, below ...string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.message(p.color(yellow, strings.TrimSpace(warningPrefix)), p.visible(p.HomeAsTilde(text)))
	for _, line := range below {
		p.messageLine(lineIndent, p.visible(p.HomeAsTilde(line)), true)
	}
}

func (p *Printer) Hint(command string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.hint(command)
}

// the caller holds the lock
func (p *Printer) hint(command string) {
	p.writeTo(p.Err, messages, false, p.commandLines(hintPrefix, command, ""))
}

func (p *Printer) Ask(action string) bool {
	p.write(question, true, p.color(blue, p.visible(action)+"? [y/N]")+" ")
	answer := ""
	// without a terminal nothing is read, and the answer is no
	if p.Asks {
		answer, _ = p.In.ReadString('\n')
	}
	if !strings.HasSuffix(answer, "\n") {
		p.write(question, false, "\n")
	}
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer == "y" || answer == "yes" {
		return true
	}
	// a no counts as failed, so that a script knows that nothing happened
	p.failed++
	p.write(question, false, aborted+"\n")
	return false
}

func (p *Printer) AskAgain(problems []error, action string) bool {
	failed := p.failed
	for _, problem := range problems {
		p.Error(problem)
	}
	if !p.Ask(action) {
		return false
	}
	// after a yes, the errors don't count
	p.failed = failed
	return true
}

// https://gist.github.com/egmontkob/eb114294efbcd5adb1944c9f3cb5feda
func (p *Printer) Link(text, address string) string {
	if !p.Terminal {
		return text + ", " + address
	}
	link := "\x1b]8;;" + p.visible(address) + "\x1b\\" + p.visible(text) + closeLink
	p.links.Store(link, true)
	return link
}

type WayOut interface {
	WayOut() string
}

type CommandOut interface {
	CommandOut() string
}

type Below interface {
	Below() []string
}

type Usage interface {
	Usage() string
}

type wrongCall interface {
	wrongCall()
}

func (p *Printer) Error(err error) {
	p.failed++
	var wrong wrongCall
	p.wrongCall = p.wrongCall || errors.As(err, &wrong)
	p.mutex.Lock()
	defer p.mutex.Unlock()
	text, below := err.Error(), []string(nil)
	var failed *process.Error
	if errors.As(err, &failed) {
		// what wraps the program's error comes first
		text = strings.TrimSuffix(text, failed.Error()) + fmt.Sprintf("%s exited with %d", failed.Command, failed.Code)
		below = Lines(failed.Stderr)
	}
	var about Below
	if errors.As(err, &about) {
		below = about.Below()
	}
	p.message(p.color(red, strings.TrimSpace(errorPrefix)), p.visible(p.HomeAsTilde(text)))
	for _, line := range below {
		p.messageLine(lineIndent, p.visible(p.HomeAsTilde(line)), false)
	}
	var way WayOut
	if errors.As(err, &way) && way.WayOut() != "" {
		p.prefixed(hintPrefix, p.visible(p.HomeAsTilde(way.WayOut())))
	}
	var command CommandOut
	if errors.As(err, &command) {
		p.hint(command.CommandOut())
	}
	var usage Usage
	if errors.As(err, &usage) {
		p.prefixed(usagePrefix, p.visible(usage.Usage()))
	}
}

// the caller holds the lock
func (p *Printer) message(word, text string) {
	p.prefixed(word+" ", text)
}

// the caller holds the lock
func (p *Printer) prefixed(prefix, text string) {
	indent := measure(prefix)
	parts := wrap(text, max(p.width()-indent, 1), true)
	var out strings.Builder
	for i, part := range parts {
		if i == 0 {
			out.WriteString(prefix + part + "\n")
		} else {
			out.WriteString(strings.Repeat(" ", indent) + part + "\n")
		}
	}
	p.writeTo(p.Err, messages, false, out.String())
}

// the caller holds the lock
func (p *Printer) messageLine(indent int, text string, byWords bool) {
	if text == "" {
		p.writeTo(p.Err, messages, false, "\n")
		return
	}
	var out strings.Builder
	for _, part := range wrap(text, max(p.width()-indent, 1), byWords) {
		out.WriteString(strings.Repeat(" ", indent) + part + "\n")
	}
	p.writeTo(p.Err, messages, false, out.String())
}

func (p *Printer) PathShown(path string) string {
	if here, err := os.Getwd(); err == nil {
		if relative, err := filepath.Rel(here, path); err == nil && relative != ".." &&
			!strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return relative
		}
	}
	return p.HomeAsTilde(path)
}

func (p *Printer) HomeAsTilde(text string) string {
	if p.Home == "" {
		return text
	}
	return strings.ReplaceAll(text, p.Home+"/", "~/")
}

func List(items []string, conjunction string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	last := len(items) - 1
	return strings.Join(items[:last], ", ") + " " + conjunction + " " + items[last]
}

func Count(number int, noun string) string {
	if number == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", number, noun)
}

func Size(bytes int64) string {
	const kib, mib = 1 << 10, 1 << 20
	switch {
	case bytes >= mib:
		return fmt.Sprintf("%d MiB", (bytes+mib/2)/mib)
	case bytes >= kib:
		return fmt.Sprintf("%d KiB", (bytes+kib/2)/kib)
	}
	return Count(int(bytes), "byte")
}

const WrongCallCode = 2

func (p *Printer) Code() int {
	switch {
	case p.wrongCall:
		return WrongCallCode
	case p.failed > 0:
		return 1
	}
	return 0
}

func (p *Printer) write(of kind, opens bool, text string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.writeTo(p.Out, of, opens, text)
}

// the caller holds the lock
func (p *Printer) writeTo(to io.Writer, of kind, opens bool, text string) {
	p.clear()
	if p.last != none && (opens || of != p.last) {
		fmt.Fprint(to, "\n")
	}
	fmt.Fprint(to, text)
	p.last = of
	p.lineOpen = !strings.HasSuffix(text, "\n")
	p.draw()
}

func (p *Printer) color(code, text string) string {
	if !p.Terminal || code == "" || text == "" {
		return text
	}
	trimmed := strings.TrimRight(text, " ")
	return "\x1b[" + code + "m" + trimmed + "\x1b[0m" + text[len(trimmed):]
}

type problem struct{ text, wayOut string }

func (p problem) Error() string  { return p.text }
func (p problem) WayOut() string { return p.wayOut }

// the hint says what the reader can't know from the error
func Problem(text, wayOut string) error {
	return problem{text, wayOut}
}

type commandProblem struct{ text, command string }

func (c commandProblem) Error() string      { return c.text }
func (c commandProblem) CommandOut() string { return c.command }

func CommandProblem(text, command string) error {
	return commandProblem{text, command}
}

type filesProblem struct {
	text  string
	files []string
}

const mostFiles = 10

func (f filesProblem) Error() string { return f.text }
func (f filesProblem) Below() []string {
	if more := len(f.files) - mostFiles; more > 0 {
		return append(slices.Clone(f.files[:mostFiles]), fmt.Sprintf("and %d more", more))
	}
	return f.files
}

func FilesProblem(text string, files []string) error {
	return filesProblem{text, files}
}

type usageError struct{ text, usage string }

func (u usageError) Error() string { return u.text }
func (u usageError) Usage() string { return u.usage }
func (usageError) wrongCall()      {}

func UsageError(text, usage string) error {
	return usageError{text, usage}
}

type wrongCallError struct{ error }

func (w wrongCallError) Unwrap() error { return w.error }
func (wrongCallError) wrongCall()      {}

func WrongCall(err error) error {
	return wrongCallError{err}
}

type Step struct {
	p            *Printer
	what, detail string
	started      time.Time
	stop         chan struct{}
	stopped      sync.WaitGroup
}

const tick = time.Second

func (p *Printer) Start(what, detail string) *Step {
	s := &Step{p: p, what: what, detail: detail, started: p.now(), stop: make(chan struct{})}
	if !p.Terminal {
		return s
	}
	p.mutex.Lock()
	if p.last != none && p.last != results {
		fmt.Fprint(p.Out, "\n")
	}
	p.last = results
	p.step = s
	p.draw()
	p.mutex.Unlock()
	s.stopped.Add(1)
	go func() {
		defer s.stopped.Done()
		ticker := time.NewTicker(tick)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
				p.mutex.Lock()
				p.clear()
				p.draw()
				p.mutex.Unlock()
			}
		}
	}()
	return s
}

func (s *Step) lines() []string {
	return s.p.rowLines(running, s.what, s.detail, fmt.Sprintf("%d s", int(s.p.now().Sub(s.started).Seconds())))
}

func (p *Printer) draw() {
	if p.step == nil || !p.Terminal {
		return
	}
	fmt.Fprint(p.Out, strings.Join(p.step.lines(), "\n"))
}

func (p *Printer) clear() {
	if p.step == nil || !p.Terminal {
		return
	}
	fmt.Fprint(p.Out, "\r\x1b[2K"+strings.Repeat("\x1b[1A\r\x1b[2K", len(p.step.lines())-1))
}

func (s *Step) end() string {
	if s.p.Terminal {
		close(s.stop)
		s.stopped.Wait()
		s.p.mutex.Lock()
		s.p.clear()
		s.p.step = nil
		s.p.mutex.Unlock()
	}
	return took(s.p.now().Sub(s.started))
}

func (s *Step) Ok(detail string) {
	s.p.row(ok, s.what, detail, s.end())
}

func (s *Step) Failed(detail string, reasons ...string) {
	s.p.failed++
	s.p.row(failed, s.what, detail, s.end())
	for _, reason := range reasons {
		s.p.Line(reason)
	}
}

// without a row, since what follows says how the step ended
func (s *Step) End() {
	s.end()
}

func took(span time.Duration) string {
	seconds := int(span.Seconds())
	switch {
	case seconds < 1:
		return ""
	case seconds < 60:
		return fmt.Sprintf("%d s", seconds)
	}
	return fmt.Sprintf("%d min %d s", seconds/60, seconds%60)
}
