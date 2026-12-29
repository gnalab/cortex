// Package output prints cortex's results, plans, questions and errors, in one form for every command.
package output

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cortex/internal/process"
)

// The columns of a row: its state, what it is about, then the detail, with the time ending at timeEnd.
const (
	stateWidth = 8
	whatWidth  = 9
	timeEnd    = 58
	// detailColumn is where a row's detail starts, and where a wrapped detail goes on.
	detailColumn = stateWidth + whatWidth
)

// The indentation of a line below a row, and of a line below that one.
const (
	lineIndent   = 2
	detailIndent = 4
)

// aborted ends a command after a no.
const aborted = "Aborted."

// maxWidth is the widest a line gets, also in a wider terminal or without one.
const maxWidth = 100

// pairGap is the space between the columns of Pairs.
const pairGap = 3

// The states of a row, each a word, with or without color.
const (
	ok      = "ok"
	failed  = "failed"
	skipped = "skipped"
	running = "..."
)

// The words that start an error, the way out of it, its usage, and something worth knowing.
const (
	errorPrefix   = "error: "
	hintPrefix    = "hint:  "
	usagePrefix   = "usage: "
	warningPrefix = "warning: "
)

// The terminal's own colors and styles, which every theme sets readably.
const (
	bold   = "1"
	faint  = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
	blue   = "34"
)

var stateColors = map[string]string{ok: green, failed: red, running: yellow}

// kind is what a line belongs to; a new kind of block starts after an empty line.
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

// Printer writes results to Out, errors and warnings to Err, and reads answers from In. It counts what failed.
type Printer struct {
	Out, Err io.Writer
	In       *bufio.Reader
	// Terminal is an Out that shows colors and lines that rewrite themselves: a terminal, without NO_COLOR.
	Terminal bool
	// Width is the terminal's width in columns, or 0 without one; no line is wider, nor wider than maxWidth.
	Width int
	// Asks is an In that is a terminal: only there is a question asked; anywhere else its answer is no, unread.
	Asks bool
	// Home is the home folder, which Paths writes as ~.
	Home   string
	failed int
	// wrong is an error of the call itself, which decides the exit code.
	wrong bool
	last  kind
	// open is a line that the last write didn't end, such as a question's.
	open  bool
	mutex sync.Mutex
	step  *Step
	// clock is the time; a test sets its own.
	clock func() time.Time
	// links are the links Link made, whole, which visible lets through.
	links sync.Map
}

func (p *Printer) now() time.Time {
	if p.clock == nil {
		return time.Now()
	}
	return p.clock()
}

// New prints to the terminal, in color if it is one and NO_COLOR is empty. https://no-color.org
func New() *Printer {
	home, _ := os.UserHomeDir()
	p := &Printer{Out: os.Stdout, Err: os.Stderr, In: bufio.NewReader(os.Stdin), Home: home,
		Terminal: isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == "", Width: terminalWidth(os.Stdout),
		Asks: isTerminal(os.Stdin)}
	process.OnInterrupt(p.interrupted)
	return p
}

// interrupted ends the line that a running step or a question left open, so what comes after cortex starts on a
// new one, and prints nothing more.
func (p *Printer) interrupted() {
	// the lock stays taken until cortex ends
	p.mutex.Lock()
	if p.open || p.step != nil && p.Terminal {
		fmt.Fprint(p.Out, "\n")
	}
	p.step = nil
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// width is how wide a line may be.
func (p *Printer) width() int {
	if p.Width > 0 && p.Width < maxWidth {
		return p.Width
	}
	return maxWidth
}

// Head is the first line: the repo and what it is about, and the lines that belong to it, such as a title, below it.
func (p *Printer) Head(repo, about string, below ...string) {
	text := p.color(bold, repo)
	if about != "" {
		text += "  " + p.visible(about)
	}
	p.write(head, false, text+"\n")
	for _, line := range below {
		p.indented(head, lineIndent, "", p.visible(line), true)
	}
}

// Ok is a result that went as it should.
func (p *Printer) Ok(what, detail string) {
	p.row(ok, what, detail, "")
}

// Failed is a result that didn't, with the lines that say why below it.
func (p *Printer) Failed(what, detail string, reasons ...string) {
	p.failed++
	p.row(failed, what, detail, "")
	for _, reason := range reasons {
		p.Line(reason)
	}
}

// Skipped is a step that didn't run, and why.
func (p *Printer) Skipped(what, detail string) {
	p.row(skipped, what, detail, "")
}

func (p *Printer) row(state, what, detail, took string) {
	p.write(results, false, strings.Join(p.format(state, what, detail, took), "\n")+"\n")
}

// format is a row as its lines: a detail too wide goes on below itself, and the time ends at timeEnd or after the
// detail's last line.
func (p *Printer) format(state, what, detail, took string) []string {
	room := p.width() - detailColumn
	if took != "" {
		room -= len(took) + 2
	}
	parts := wrap(p.visible(detail), max(room, 1), true)
	start := p.color(stateColors[state], pad(state, stateWidth)) + pad(p.visible(what), whatWidth)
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

func pad(text string, width int) string {
	if length := measure(text); length < width {
		return text + strings.Repeat(" ", width-length)
	}
	return text + " "
}

// Line is something to know below a result, or a line of what will happen.
func (p *Printer) Line(text string) {
	p.indented(lines, lineIndent, "", p.visible(text), true)
}

// Detail belongs to the line above it, such as a git command or the reason of a failure.
func (p *Printer) Detail(text string) {
	p.indented(lines, detailIndent, faint, p.visible(text), true)
}

// indented writes text at an indentation, in the color of the code, wrapped at the width with the same indentation:
// by words, or for text whose spaces count, by characters.
func (p *Printer) indented(of kind, indent int, code, text string, words bool) {
	p.indentedAfter(of, false, indent, "", code, text, words)
}

// indentedAfter is indented, in a block of its own if opens, with each line of the text after the marker, which a
// wrapped line repeats.
func (p *Printer) indentedAfter(of kind, opens bool, indent int, marker, code, text string, words bool) {
	if text == "" && marker == "" {
		p.write(of, opens, "\n")
		return
	}
	var out strings.Builder
	for _, part := range wrap(text, max(p.width()-indent-len(marker), 1), words) {
		out.WriteString(strings.Repeat(" ", indent) + p.color(code, marker+part) + "\n")
	}
	p.write(of, opens, out.String())
}

// Pairs are lines of two columns, the first as wide as its widest, and the second cut where the line would wrap.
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

// Command is a command that a dry run lists, in a block of its own.
func (p *Printer) Command(text string) {
	p.indented(commands, lineIndent, "", p.visible(text), true)
}

// Text is a line of its own, such as where to read more.
func (p *Printer) Text(text string) {
	p.indented(texts, 0, "", p.visible(text), true)
}

// Gap is an empty line inside a block.
func (p *Printer) Gap() {
	p.write(lines, false, "\n")
}

// Raw is another program's output, below the line it belongs to, line by line as it wrote them.
func (p *Printer) Raw(text string) {
	for _, line := range Lines(text) {
		p.indented(program, lineIndent, faint, p.visible(line), false)
	}
}

// Warning is something worth knowing, with the lines that belong to it below it.
func (p *Printer) Warning(text string, below ...string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.message(p.color(yellow, strings.TrimSpace(warningPrefix)), p.visible(p.Paths(text)))
	for _, line := range below {
		p.messageLine(lineIndent, p.visible(p.Paths(line)), true)
	}
}

// Hint is the way on after something that stopped, which is no error of its own.
func (p *Printer) Hint(text string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.prefixed(hintPrefix, p.visible(p.Paths(text)))
}

// Ask asks a question that names its action, with no as the default: y or yes answers it; anything else, Enter, no
// answer and an In that isn't a terminal, is no, which ends the command with Aborted. and exit code 1, so that a
// script knows nothing happened.
func (p *Printer) Ask(action string) bool {
	p.write(question, true, p.color(blue, p.visible(action)+"? [y/N]")+" ")
	answer := ""
	if p.Asks {
		answer, _ = p.In.ReadString('\n')
	}
	if !strings.HasSuffix(answer, "\n") {
		p.write(question, false, "\n")
	}
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer == "y" || answer == "yes" {
		return true
	}
	p.failed++
	p.write(question, false, aborted+"\n")
	return false
}

// Link is text that opens the address in a terminal that supports it; elsewhere the address follows the text.
// https://gist.github.com/egmontkob/eb114294efbcd5adb1944c9f3cb5feda
func (p *Printer) Link(text, address string) string {
	if !p.Terminal {
		return text + ", " + address
	}
	link := "\x1b]8;;" + p.visible(address) + "\x1b\\" + p.visible(text) + closeLink
	p.links.Store(link, true)
	return link
}

// WayOut is an error with a hint below it.
type WayOut interface {
	WayOut() string
}

// Usage is an error of the command line, with the form the command takes.
type Usage interface {
	Usage() string
}

// wrongCall is the mark of an error of the call itself: a command, an argument, an option or a value it doesn't take.
type wrongCall interface {
	wrongCall()
}

// Error names the thing and the reason, and on the next line the way out or the usage if the error has one; a
// program that failed is named with its command and exit code, and what it wrote follows line by line. It counts as
// failed, or as a wrong call.
func (p *Printer) Error(err error) {
	p.failed++
	var wrong wrongCall
	p.wrong = p.wrong || errors.As(err, &wrong)
	p.mutex.Lock()
	defer p.mutex.Unlock()
	text, below := err.Error(), ""
	var failed *process.Error
	if errors.As(err, &failed) {
		// what wraps the program's error comes first
		text = strings.TrimSuffix(text, failed.Error()) + fmt.Sprintf("%s exited with %d", failed.Command, failed.Code)
		below = failed.Stderr
	}
	p.message(p.color(red, strings.TrimSpace(errorPrefix)), p.visible(p.Paths(text)))
	for _, line := range Lines(below) {
		p.messageLine(lineIndent, p.visible(p.Paths(line)), false)
	}
	var way WayOut
	if errors.As(err, &way) && way.WayOut() != "" {
		p.prefixed(hintPrefix, p.visible(p.Paths(way.WayOut())))
	}
	var usage Usage
	if errors.As(err, &usage) {
		p.prefixed(usagePrefix, p.visible(usage.Usage()))
	}
}

// message is a line of Err that starts with a word such as error:, colored as given; the caller holds the lock.
func (p *Printer) message(word, text string) {
	p.prefixed(word+" ", text)
}

// prefixed is a line of Err after its prefix, wrapped below the text; the caller holds the lock.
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

// messageLine is a line of Err below a message, indented; the caller holds the lock.
func (p *Printer) messageLine(indent int, text string, words bool) {
	if text == "" {
		p.writeTo(p.Err, messages, false, "\n")
		return
	}
	var out strings.Builder
	for _, part := range wrap(text, max(p.width()-indent, 1), words) {
		out.WriteString(strings.Repeat(" ", indent) + part + "\n")
	}
	p.writeTo(p.Err, messages, false, out.String())
}

// Path is a path as the owner reads it: from the current folder if it lies there, otherwise from ~.
func (p *Printer) Path(path string) string {
	if here, err := os.Getwd(); err == nil {
		if relative, err := filepath.Rel(here, path); err == nil && relative != ".." &&
			!strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return relative
		}
	}
	return p.Paths(path)
}

// Paths writes the home folder in text as ~.
func (p *Printer) Paths(text string) string {
	if p.Home == "" {
		return text
	}
	return strings.ReplaceAll(text, p.Home+"/", "~/")
}

// List is the items with a comma between them and the conjunction, such as and, before the last.
func List(items []string, conjunction string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	last := len(items) - 1
	return strings.Join(items[:last], ", ") + " " + conjunction + " " + items[last]
}

// Count is a number with its noun, in the plural where it isn't one.
func Count(number int, noun string) string {
	if number == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", number, noun)
}

// Size is a number of bytes, exact, with a comma between thousands.
func Size(bytes int64) string {
	digits := fmt.Sprint(bytes)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	if bytes == 1 {
		return "1 byte"
	}
	return digits + " bytes"
}

// WrongCallCode is the exit code after a wrong call; anything else that fails ends with 1.
const WrongCallCode = 2

// Code is the exit code: 0 only if nothing failed.
func (p *Printer) Code() int {
	switch {
	case p.wrong:
		return WrongCallCode
	case p.failed > 0:
		return 1
	}
	return 0
}

// write prints text of a kind to Out, after an empty line if it opens a block or the kind of block changes, and keeps
// a running step below it.
func (p *Printer) write(of kind, opens bool, text string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.writeTo(p.Out, of, opens, text)
}

// writeTo is write to Out or Err; the caller holds the lock.
func (p *Printer) writeTo(to io.Writer, of kind, opens bool, text string) {
	p.clear()
	if p.last != none && (opens || of != p.last) {
		fmt.Fprint(to, "\n")
	}
	fmt.Fprint(to, text)
	p.last = of
	p.open = !strings.HasSuffix(text, "\n")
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

// Problem is an error with a hint: a command, or what the reader can't know from the error.
func Problem(text, wayOut string) error {
	return problem{text, wayOut}
}

type usageError struct{ text, usage string }

func (u usageError) Error() string { return u.text }
func (u usageError) Usage() string { return u.usage }
func (usageError) wrongCall()      {}

// UsageError is an error of the command line, and the form the command takes.
func UsageError(text, usage string) error {
	return usageError{text, usage}
}

type wrongCallError struct{ error }

func (w wrongCallError) Unwrap() error { return w.error }
func (wrongCallError) wrongCall()      {}

// WrongCall is err as an error of the call itself, such as a command that doesn't exist or a value an option doesn't take.
func WrongCall(err error) error {
	return wrongCallError{err}
}

// Step is something that runs for a while: in a terminal its row shows the seconds until its result replaces it.
type Step struct {
	p            *Printer
	what, detail string
	started      time.Time
	stop         chan struct{}
	stopped      sync.WaitGroup
}

// tick is how often a running step's seconds change.
const tick = time.Second

// Start begins a step.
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

// lines are the running step's row, with its seconds in the column of the time, as drawn.
func (s *Step) lines() []string {
	return s.p.format(running, s.what, s.detail, fmt.Sprintf("%d s", int(s.p.now().Sub(s.started).Seconds())))
}

// draw shows the running step, if there is one, below what is printed; the cursor stays at its end.
func (p *Printer) draw() {
	if p.step == nil || !p.Terminal {
		return
	}
	fmt.Fprint(p.Out, strings.Join(p.step.lines(), "\n"))
}

// clear takes the running step's lines away again.
func (p *Printer) clear() {
	if p.step == nil || !p.Terminal {
		return
	}
	fmt.Fprint(p.Out, "\r\x1b[2K"+strings.Repeat("\x1b[1A\r\x1b[2K", len(p.step.lines())-1))
}

// end stops the step's seconds and takes its lines away.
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

// Ok ends the step as it should.
func (s *Step) Ok(detail string) {
	s.p.row(ok, s.what, detail, s.end())
}

// Failed ends the step with what failed, and the reasons below it.
func (s *Step) Failed(detail string, reasons ...string) {
	s.p.failed++
	s.p.row(failed, s.what, detail, s.end())
	for _, reason := range reasons {
		s.p.Line(reason)
	}
}

// Held ends the step as failed, but leaves the exit code to what follows: a question the owner may answer with yes,
// or an error.
func (s *Step) Held(detail string) {
	s.p.row(failed, s.what, detail, s.end())
}

// Skipped ends a step that didn't do what it was for, and why.
func (s *Step) Skipped(detail string) {
	s.p.row(skipped, s.what, detail, s.end())
}

// End ends the step without a row of its own, since what follows says how it ended.
func (s *Step) End() {
	s.end()
}

// took is a time span as a row shows it: whole seconds, with minutes from one on; nothing below a second.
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
