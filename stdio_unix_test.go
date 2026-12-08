//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package pty_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/skarm/pty"
)

func (p *terminalProbe) output() string {
	p.mu.Lock()
	v := string(p.data)
	p.mu.Unlock()

	return v
}

func TestChildStdioHelper(t *testing.T) {
	mode := fixtureMode("PTY_STDIO_HELPER")
	switch mode {
	case "":
		return
	case "blocking":
		checkChildStdioBlocking()
	case "controlling_terminal":
		checkChildControllingTerminal(t)
	default:
		t.Fatalf("unknown stdio fixture mode %q", mode)
	}
}

func checkChildStdioBlocking() {
	for fd := range 3 {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil || flags&unix.O_NONBLOCK != 0 {
			fmt.Printf("NONBLOCK:%d:%v\n", fd, err)
			os.Exit(1)
		}
	}
	fmt.Println("STDIO_BLOCKING")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(0)
}

func checkChildControllingTerminal(t *testing.T) {
	t.Helper()
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open controlling terminal: %v", err)
	}
	t.Cleanup(func() {
		if err := terminal.Close(); err != nil {
			t.Errorf("close controlling terminal: %v", err)
		}
	})
	if _, err := fmt.Fprintln(terminal, "CHILD_CONTROLLING_TERMINAL"); err != nil {
		t.Fatalf("write to controlling terminal: %v", err)
	}
	if got, err := bufio.NewReader(terminal).ReadString('\n'); got != "done\n" || err != nil {
		t.Fatalf("read from controlling terminal = %q, %v, want %q", got, err, "done\n")
	}
}

func TestChildStdioIsBlocking(t *testing.T) {
	testChildStdio(t, "blocking", "STDIO_BLOCKING")
}

func TestChildHasControllingTerminal(t *testing.T) {
	testChildStdio(t, "controlling_terminal", "CHILD_CONTROLLING_TERMINAL")
}

func testChildStdio(t *testing.T, mode, marker string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	term := newTerminal(t)
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := pty.Command{
		Path: path,
		Args: fixtureArgs("TestChildStdioHelper"),
		Env:  append(os.Environ(), "PTY_STDIO_HELPER="+mode),
	}
	process, err := term.Start(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		_, waitErr = process.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = process.Kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("child was not reaped during cleanup")
		}
	})
	probe := newTerminalProbe(t, term)
	if err := probe.expect(ctx, 0, []byte(marker)); err != nil {
		t.Fatalf("child terminal output %q: %v", probe.output(), err)
	}
	if _, err := term.Write([]byte("done\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("Wait did not complete: %v, child output %q", ctx.Err(), probe.output())
	}
	if waitErr != nil {
		select {
		case <-probe.done:
		case <-ctx.Done():
		}
		t.Fatalf("Wait: %v, child output %q", waitErr, probe.output())
	}
}
