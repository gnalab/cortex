// What cortex does on SIGINT and SIGTERM: it cleans up and ends as the signal would, so that the shell sees the signal.
// https://www.cons.org/cracauer/sigint.html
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

// a terminal sends the signal to cortex and its program at once, so cortex's own arrives within this time
const interruptWait = time.Second

var interrupts = struct {
	sync.Mutex
	arrived  chan struct{}
	signals  chan os.Signal
	removals map[int]func()
	next     int
	last     func()
}{arrived: make(chan struct{})}

func OnInterrupt(last func()) {
	interrupts.Lock()
	defer interrupts.Unlock()
	interrupts.last = last
	listen()
}

func Temporary(remove func()) (done func()) {
	interrupts.Lock()
	defer interrupts.Unlock()
	return register(remove)
}

// the caller holds the lock
func register(remove func()) (done func()) {
	listen()
	number := interrupts.next
	interrupts.next++
	interrupts.removals[number] = remove
	// done removes it too, unless an interrupt already has
	return func() {
		interrupts.Lock()
		defer interrupts.Unlock()
		if removal, ok := interrupts.removals[number]; ok {
			delete(interrupts.removals, number)
			removal()
		}
	}
}

// the caller holds the lock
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
	// the signal ends cortex, so nothing reads the end of the program as its result
	case <-interrupts.arrived:
		select {}
	case <-time.After(interruptWait):
	}
}
