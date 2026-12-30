// A program with a time limit: it has no terminal to ask on, and the limit or an interrupt ends it with what it started.
package process

import (
	"errors"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"
)

func runApart(command *exec.Cmd, limit time.Duration) error {
	// what stays after a normal end, such as git's credential cache, may keep the output open
	command.WaitDelay = time.Second
	var over atomic.Bool
	end, err := startApart(command, &over)
	if err != nil {
		return err
	}
	// after an interrupt it waits there until the signal ends cortex
	defer end()
	defer time.AfterFunc(limit, end).Stop()
	err = command.Wait()
	over.Store(true)
	awaitInterrupt(err)
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

func startApart(command *exec.Cmd, over *atomic.Bool) (end func(), err error) {
	// held until end is registered, so an interrupt comes before the start or finds end
	interrupts.Lock()
	defer interrupts.Unlock()
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// gpg's agent asks on the terminal that it names: https://www.gnupg.org/documentation/manuals/gnupg/Invoking-GPG_002dAGENT.html
	command.Env = Without(command.Environ(), "GPG_TTY")
	if err := command.Start(); err != nil {
		return nil, err
	}
	return register(func() {
		if !over.Load() {
			syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
	}), nil
}
