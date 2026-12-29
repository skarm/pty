# pty

A Go library for Unix pseudo-terminals and Windows ConPTY, with one
`Terminal` / `Process` API.

This repository is a fork of [creack/pty](https://github.com/creack/pty).
It uses the import path `github.com/skarm/pty` and retains the upstream MIT
license. The [license file](LICENSE) also contains the Go BSD terms for the
Solaris assembly.

## Install

Requires Go 1.26 or later.

```sh
go get github.com/skarm/pty
```

## API

```go
terminal, err := pty.Open()
```

`Open()` creates a terminal with 80 columns and 24 rows. Use
`OpenWithSize(Winsize{Rows: 40, Cols: 120})` to select a different initial size.
`Terminal` implements `io.ReadWriteCloser` and has:

- `Start(ctx, Command) (*Process, error)` — attach one child process.
- `Resize(Winsize) error` — change terminal dimensions.
- `Size() (Winsize, error)` — read the current dimensions.
- `SetMode(Mode) error` — configure echo and canonical input before Start on
  Linux, macOS, FreeBSD, OpenBSD, NetBSD, and DragonFly BSD. Other platforms
  return `ErrUnsupported`.
- `Close() error` — release terminal resources; repeated calls are safe.
- `WriteContext(ctx, []byte) (int, error)` — cancel one input write without
  closing the terminal or killing its process; queued writers also observe ctx.
- `Interrupt(ctx) error` — send SIGINT to the Unix foreground process group, or
  Ctrl+C input through Windows ConPTY. With Windows processed input disabled,
  the application receives the Ctrl+C byte instead of a console control event.
- `SendEOF(ctx) (int, error)` — send the current canonical EOF character on Unix.
  Noncanonical mode, Windows ConPTY, and settings that disable, transform, or
  repurpose the EOF character return `ErrUnsupported`.
  This operation does not close input or output and does not substitute Ctrl+Z.

`Command` contains `Path`, `Args`, `Dir` and `Env`. `Args` excludes the program
name. Arguments are passed directly; use an explicit shell command when shell
syntax is needed. A nil `Env` inherits the parent environment; a non-nil slice
replaces it. Windows preserves required `SYSTEMROOT`. Use absolute paths for
Windows drive-relative executable names. Windows rejects `.bat` and `.cmd`
targets with `ErrUnsupported`. To run a batch script, select the command
interpreter explicitly and follow its quoting rules. Environment entries
containing NUL are rejected. Windows also rejects malformed name=value entries.

`Process` provides `PID() int`, `Kill() error`, `Stop(ctx) error` and
`Wait() (*os.ProcessState, error)`. Wait is safe to call repeatedly or
concurrently. A nonzero exit status returns an `*exec.ExitError`. The library
reaps the child even if Wait is not called.

On Unix, Stop sends SIGTERM to the direct child and waits; if its context
expires, Stop kills and reaps the child and returns the context error. Stop
leaves the terminal open. The operating system can signal other processes when
the child's terminal session ends. Windows returns ErrUnsupported for Stop
because ConPTY has no equivalent portable graceful signal.

## Existing terminals

Use an open `*os.File` directly. These functions never close the file or
start a process. For example, to run an interactive operation in raw mode
and report any error restoring the original settings:

```go
func withRawInput(run func() error) (err error) {
    state, err := pty.MakeRaw(os.Stdin)
    if err != nil {
        return err
    }
    defer func() {
        err = errors.Join(err, pty.Restore(os.Stdin, state))
    }()
    return run()
}
```

- `IsTerminal(file)` checks whether a file refers to a terminal.
- `GetSize(file)` returns a `Winsize`. Use stdout for the visible console
  window on Windows. `SetSize(file, size)` changes dimensions on Unix only.
- `GetMode(file)` and `SetMode(file, mode)` control echo and canonical input.
  Turning both off still leaves signal handling and byte conversions unchanged.
- `ReadPassword(file)` reads one line without echo and restores the previous
  settings. It returns the bytes without the line ending. The caller prints
  the prompt and any trailing newline. Use `pty.ReadPassword(os.Stdin)` for
  interactive password input.
- `GetState(file)` saves settings without changing them. `MakeRaw(file)`
  also disables line processing, echo and signal handling for control keys.
  Use `Restore(file, state)` on the same terminal. Sizes are never restored.

On Windows, use console input for mode and state operations. Echo requires
canonical input. Raw mode enables virtual terminal input. Coordinate changes
across files referring to the same terminal and restore in reverse order.

## Example

This program runs a command that finishes without interactive input and copies
its terminal output to stdout. Pass the executable and its arguments on the
program's command line. If stdout is a pipe, its reader must keep draining it.
Canceling the context stops the child and terminal I/O, but a write already
blocked on stdout can still wait for the pipe reader.

```go
package main

import (
    "context"
    "errors"
    "io"
    "log"
    "os"
    "os/signal"
    "syscall"

    "github.com/skarm/pty"
)

func run(ctx context.Context, args []string) error {
    if len(args) == 0 {
        return errors.New("usage: terminal <program> [args...]")
    }
    terminal, err := pty.Open()
    if err != nil {
        return err
    }
    defer func() { _ = terminal.Close() }()

    process, err := terminal.Start(ctx, pty.Command{
        Path: args[0],
        Args: args[1:],
    })
    if err != nil {
        return err
    }
    // A descendant can keep the PTY open after the direct child exits.
    // Let Start handle cancellation while that child is still running.
    stopOutput := context.AfterFunc(ctx, func() {
        _, _ = process.Wait()
        _ = terminal.Close()
    })
    defer stopOutput()

    _, readErr := io.Copy(os.Stdout, terminal)
    if readErr != nil {
        _ = process.Kill()
    }
    _, waitErr := process.Wait()
    return errors.Join(readErr, waitErr, terminal.Close())
}

func main() {
    // Let writes to a broken stdout pipe return an error so run can reap the child.
    brokenPipe := make(chan os.Signal, 1)
    signal.Notify(brokenPipe, syscall.SIGPIPE)
    defer signal.Stop(brokenPipe)

    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
    defer stop()
    if err := run(ctx, os.Args[1:]); err != nil {
        log.Fatal(err)
    }
}
```

For an interactive application, service input and output concurrently with
`terminal.Write` and `terminal.Read`. The caller owns any input reader: a reader
that can block indefinitely, such as stdin, needs its own cancellation strategy.
Forward resize notifications by calling `terminal.Resize` with the new size.
Use `WriteContext` when an individual input operation needs cancellation.
`Write`, `WriteContext` and `SendEOF` are serialized independently of output
reads. On Windows, `Interrupt` uses that same queue. On Unix, `Interrupt` can
send SIGINT while a write is pending. An expired or canceled queued operation
does not reach input.
Partial input writes return the reported byte count and are not rolled back;
do not automatically resend them. A write completed concurrently with
cancellation may return success. Canceling an input operation leaves the
terminal available for subsequent writes.

`Interrupt` requests interruption and does not guarantee process exit.
`SendEOF` assumes the platform's usual line discipline and writes one configured
character. If the canonical line buffer is
nonempty, the terminal can deliver the pending line without ending input. A
preceding literal-next character can make the terminal treat EOF as ordinary
input. Windows has no equivalent canonical EOF operation in ConPTY. Ctrl+Z
interpretation depends on the client application, so the library returns
`ErrUnsupported` without sending input.

On Linux, if the slave is exclusive and reopening it returns `EBUSY`,
`SendEOF` can inspect a matching stdio descriptor of the direct child.
This requires Linux 5.6 or later and permission to use `pidfd_getfd` on
the child. If no such descriptor can be inspected, `SendEOF` returns `EBUSY`.

## Lifecycle

A terminal permits one successful Start. A failed Start may be retried.
Canceling its context while the child is running kills the child and closes the
terminal. After the child exits, use Close to abort any remaining output I/O.
Kill terminates the child process; it does not replace closing the terminal.

On Windows, the library closes ConPTY after the direct child exits. An explicit
Close forcibly terminates and reaps a running direct child before closing
ConPTY. Other console clients that are still attached receive
`CTRL_CLOSE_EVENT` during teardown.

Wait reports the process result independently of output consumption. Read
concurrently while the child runs and continue to EOF before Close. Close
discards unread output. Some Unix systems can discard unread PTY output during
terminal teardown when a short-lived child exits, so reading to EOF cannot
guarantee preservation of bytes not yet read from the kernel.
Always close the terminal, including when Start fails.

## Platforms

Unix uses native PTYs; Windows uses ConPTY without CGO. Windows requires
Windows 10 1809 / Windows Server 2019 or later. Rows and columns must be between
1 and 32767. Pixel dimensions (`X`, `Y`) are available on Unix; Windows requires
both to be zero. Windows Size returns the last successfully requested size,
since ConPTY does not expose a size query. Windows output is UTF-8 with virtual
terminal escape sequences.
The host owns overlapped pipe endpoints opened through Go and verifies deadline
support before Open succeeds; failure to register with the runtime poller is
returned as an error.

On Linux, Open uses `TIOCGPTPEER` when available. Without it, Open verifies the
slave against the master's `devpts` instance and PTY number. If the original
`ptmx` node lives outside `devpts`, the fallback verifies its path and allocates
a fresh pair through the `ptmx` node inside the corresponding `devpts` mount.
That node must be openable by the caller.

On Linux and Darwin, Open requires a pollable master and fails if Go's poller
cannot register it. Close can interrupt an outstanding read even while the child
holds the slave open.

Plan 9 and AIX return `ErrUnsupported`.

## Checks

CI is configured for Go 1.26 and 1.27 on Linux, macOS, Windows Server 2022 and
Windows Server 2025. It includes lint, vet, race checks, repeated lifecycle tests
and a Linux GC stack-shrink regression. Cross-build checks cover the remaining
targets in `test_crosscompile.sh` and compile platform-specific test binaries.

Runtime tests have run on macOS and Linux ARM64, FreeBSD/OpenBSD/NetBSD ARM64
VMs, DragonFly BSD x86-64 under QEMU, and Windows 11 ARM64. Windows amd64 and
386 test binaries have also run under Windows ARM64 emulation. The Windows
Server CI jobs above have not been run from this fork yet.
