// What cortex does when SIGINT or SIGTERM interrupts it: it removes what it made for the time being, ends its output,
// and ends as the signal would, so the shell sees the signal. https://www.cons.org/cracauer/sigint.html
package process

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// interruptWait is how long a program that a signal ended waits for cortex's own interrupt, which a terminal sends to
// both at once.
const interruptWait = time.Second

var interrupts = struct {
	sync.Mutex
	// arrived is closed once a signal arrives.
	arrived chan struct{}
	signals chan os.Signal
	// removals are what is temporary now, by the number Temporary gave it.
	removals map[int]func()
	next     int
	// last ends the output, after the removals.
	last func()
}{arrived: make(chan struct{})}

// OnInterrupt sets what runs last when cortex is interrupted, after the removals, such as the end of the output's
// line.
func OnInterrupt(last func()) {
	interrupts.Lock()
	defer interrupts.Unlock()
	interrupts.last = last
	listen()
}

// Temporary registers the removal of something temporary, which runs if cortex is interrupted before done; done
// runs it otherwise, once.
func Temporary(remove func()) (done func()) {
	interrupts.Lock()
	defer interrupts.Unlock()
	listen()
	number := interrupts.next
	interrupts.next++
	interrupts.removals[number] = remove
	return func() {
		interrupts.Lock()
		defer interrupts.Unlock()
		if removal, ok := interrupts.removals[number]; ok {
			delete(interrupts.removals, number)
			removal()
		}
	}
}

// listen starts waiting for a signal, once; the caller holds the lock.
func listen() {
	if interrupts.signals != nil {
		return
	}
	interrupts.removals = map[int]func(){}
	interrupts.signals = make(chan os.Signal, 1)
	signal.Notify(interrupts.signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		received := <-interrupts.signals
		close(interrupts.arrived)
		// the lock stays taken, so nothing removes or registers anything after this
		interrupts.Lock()
		for _, removal := range interrupts.removals {
			removal()
		}
		if interrupts.last != nil {
			interrupts.last()
		}
		signal.Reset(received)
		syscall.Kill(os.Getpid(), received.(syscall.Signal))
		select {}
	}()
}

// awaitInterrupt waits, after a program that SIGINT or SIGTERM ended, for the same signal to reach cortex, which then
// ends; so nothing reads the program's end as its result. Without that signal it returns after interruptWait.
func awaitInterrupt(err error) {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGINT && status.Signal() != syscall.SIGTERM {
		return
	}
	select {
	case <-interrupts.arrived:
		select {}
	case <-time.After(interruptWait):
	}
}
