// Runs this test binary in a terminal of its own: https://man7.org/linux/man-pages/man7/pty.7.html
package process_test

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func inTerminal(t *testing.T, arguments ...string) string {
	t.Helper()
	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	number, unlocked := int32(0), int32(0)
	for request, value := range map[uintptr]*int32{syscall.TIOCGPTN: &number, syscall.TIOCSPTLCK: &unlocked} {
		if _, _, failed := syscall.Syscall(syscall.SYS_IOCTL, terminal.Fd(), request, uintptr(unsafe.Pointer(value))); failed != 0 {
			t.Fatal(failed)
		}
	}
	side, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	program := exec.Command(os.Args[0], arguments...)
	program.Stdin, program.Stdout, program.Stderr = side, side, side
	program.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	side.Close()
	defer time.AfterFunc(10*time.Second, func() { program.Process.Kill() }).Stop()
	// it ends with an error once nobody has the other side
	text, _ := io.ReadAll(terminal)
	program.Wait()
	return string(text)
}
