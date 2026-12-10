package pty_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/skarm/pty"

	"golang.org/x/sys/unix"
)

func TestTerminalWithoutTIOCGPTPEER(t *testing.T) {
	const testName = "TestTerminalWithoutTIOCGPTPEER"
	const fixtureKey = "PTY_TEST_PEER_UNAVAILABLE"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	if fixtureMode(fixtureKey) == "" {
		path, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, path, append([]string{"-test.v"}, fixtureArgs(testName)...)...)
		cmd.Env = append(os.Environ(), fixtureKey+"=1")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("run with TIOCGPTPEER unavailable: %v\n%s", err, output)
		}
		if bytes.Contains(output, []byte("--- SKIP: "+testName)) {
			t.Skipf("seccomp fixture unavailable: %s", output)
		}
		if !bytes.Contains(output, []byte("--- PASS: "+testName)) {
			t.Fatalf("fixture did not run:\n%s", output)
		}
		return
	}

	// The filter remains on this thread until the fixture exits.
	runtime.LockOSThread()
	if err := makeLinuxPeerIOCTLUnavailable(); err != nil {
		if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skipf("install seccomp filter: %v", err)
		}
		t.Fatal(err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ^uintptr(0), unix.TIOCGPTPEER, 0); errno != unix.ENOTTY {
		t.Fatalf("filtered TIOCGPTPEER = %v, want ENOTTY", errno)
	}

	terminal := newTerminal(t)
	_, slave := pty.NativeFiles(terminal)
	configureInput(t, slave, func(settings *unix.Termios) {
		settings.Lflag |= unix.ICANON
		settings.Lflag &^= unix.ECHO
		settings.Cc[unix.VEOF] = 7
	})
	child, err := terminal.Start(ctx, pty.Command{Path: "/bin/cat"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Kill(); _, _ = child.Wait() })
	probe := newTerminalProbe(t, terminal)
	const line = "legacy peer\n"
	if n, err := terminal.WriteContext(ctx, []byte(line)); n != len(line) || err != nil {
		t.Fatalf("write via devpts fallback = %d, %v", n, err)
	}
	if err := probe.expect(ctx, 0, []byte("legacy peer")); err != nil {
		t.Fatalf("child did not read from the matching slave: %v", err)
	}
	if n, err := terminal.SendEOF(ctx); n != 1 || err != nil {
		t.Fatalf("SendEOF via devpts fallback = %d, %v, want 1, nil", n, err)
	}
	if _, err := child.Wait(); err != nil {
		t.Fatalf("child did not receive EOF: %v", err)
	}
	select {
	case <-probe.done:
		if !errors.Is(probe.err, io.EOF) {
			t.Fatalf("master read after child exit = %v, want EOF", probe.err)
		}
	case <-ctx.Done():
		t.Fatalf("master did not reach EOF: %v", ctx.Err())
	}
}

func makeLinuxPeerIOCTLUnavailable() error {
	const requestOffset = 16 + 8 // seccomp_data.args[1].
	var lowWordOffset uint32 = requestOffset
	if binary.NativeEndian.Uint32([]byte{0, 0, 0, 1}) == 1 {
		lowWordOffset += 4
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // seccomp_data.nr.
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 3, K: unix.SYS_IOCTL},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: lowWordOffset},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: unix.TIOCGPTPEER},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOTTY)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	_, _, errno := unix.Syscall6(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
