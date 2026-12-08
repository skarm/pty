package pty_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skarm/pty"
)

const timeout = time.Second

const (
	roundTripResultFile = "pty-result.json"
	roundTripMarker     = "PTY_RESULT:готово"
)

func TestOpen(t *testing.T) {
	t.Parallel()
	terminal := newTerminal(t)
	got, err := terminal.Size()
	if err != nil || got != (pty.Winsize{Rows: 24, Cols: 80}) {
		t.Fatalf("initial size: %+v, %v", got, err)
	}
}

func TestOpenWithSize(t *testing.T) {
	want := pty.Winsize{Rows: 37, Cols: 97}
	term, err := pty.OpenWithSize(want)
	if err != nil {
		t.Fatalf("OpenWithSize(%+v): %v", want, err)
	}
	t.Cleanup(func() {
		if err := term.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if got, err := term.Size(); err != nil || got != want {
		t.Fatalf("Size immediately after OpenWithSize = %+v, %v, want %+v", got, err, want)
	}
}

func TestOpenWithSizeRejectsInvalidDimensions(t *testing.T) {
	for _, size := range []pty.Winsize{{Rows: 0, Cols: 80}, {Rows: 24, Cols: 0}, {Rows: 32768, Cols: 80}, {Rows: 24, Cols: 32768}} {
		term, err := pty.OpenWithSize(size)
		if term != nil {
			_ = term.Close()
		}
		if term != nil || err == nil {
			t.Errorf("OpenWithSize(%+v) = %v, %v, want nil terminal and a validation error", size, term, err)
		}
	}
}

func testOpenWithSizeSetsChildTerminalSize(t *testing.T, want pty.Winsize) {
	t.Helper()
	term, err := pty.OpenWithSize(want)
	if err != nil {
		t.Fatalf("OpenWithSize(%+v): %v", want, err)
	}
	t.Cleanup(func() { _ = term.Close() })
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := pty.Command{
		Path: path,
		Args: fixtureArgs("TestOpenWithSizeChild"),
		Env:  append(os.Environ(), "PTY_INITIAL_SIZE_CHILD=1"),
	}
	process, err := term.Start(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
	probe := newTerminalProbe(t, term)
	marker := fmt.Appendf(nil, "PTY_INITIAL_SIZE:%d:%d:%d:%d;", want.Rows, want.Cols, want.X, want.Y)
	if err := probe.expect(ctx, 0, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(term, "done\r"); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err != nil {
		t.Fatal(err)
	}
}

func reportInitialTerminalSize(t *testing.T, size pty.Winsize) {
	t.Helper()
	fmt.Printf("PTY_INITIAL_SIZE:%d:%d:%d:%d;\n", size.Rows, size.Cols, size.X, size.Y)
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalResizeBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		size pty.Winsize
	}{
		{"zero_size", pty.Winsize{}},
		{"zero_rows", pty.Winsize{Cols: 80}},
		{"zero_columns", pty.Winsize{Rows: 24}},
		{"rows_above_limit", pty.Winsize{Rows: 32768, Cols: 80}},
		{"columns_above_limit", pty.Winsize{Rows: 24, Cols: 32768}},
		{"rows_at_uint16_limit", pty.Winsize{Rows: 65535, Cols: 80}},
		{"columns_at_uint16_limit", pty.Winsize{Rows: 24, Cols: 65535}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newTerminal(t)
			if err := term.Resize(tc.size); err == nil {
				t.Fatalf("Resize(%+v) succeeded, want an error", tc.size)
			}
			want := pty.Winsize{Rows: 24, Cols: 80}
			if got, err := term.Size(); err != nil || got != want {
				t.Fatalf("Size after Resize(%+v) = %+v, %v, want %+v", tc.size, got, err, want)
			}
		})
	}
}

func TestTerminalStartRejectsInvalidInputs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		command pty.Command
		wantErr error
	}{
		{"canceled_context", canceledContext(t), terminalFixture(t, "exit"), context.Canceled},
		{"nil_context", nil, pty.Command{Path: "unused"}, os.ErrInvalid},
		{"empty_path", t.Context(), pty.Command{}, nil},
		{"missing_executable", t.Context(), pty.Command{Path: filepath.Join(t.TempDir(), "missing-program")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newTerminal(t)
			process, err := term.Start(tc.ctx, tc.command)
			if process != nil {
				t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
			}
			if process != nil || err == nil || tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("Start(%q) = %v, %v, want nil process and an error (sentinel %v)", tc.command.Path, process, err, tc.wantErr)
			}
		})
	}
}

func canceledContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func TestTerminalRejectsUninitializedReceiver(t *testing.T) {
	for _, terminal := range []*pty.Terminal{nil, {}} {
		if _, err := terminal.Size(); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("Size: %v", err)
		}
		if err := terminal.Resize(pty.Winsize{Rows: 24, Cols: 80}); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("Resize: %v", err)
		}
		if _, err := terminal.Read(nil); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("Read: %v", err)
		}
		if _, err := terminal.Write(nil); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("Write: %v", err)
		}
		if err := terminal.Close(); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("Close: %v", err)
		}
	}
}

func TestTerminalRejectsInvalidEnvironment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	term := newTerminal(t)
	invalid := [][]string{
		{"BAD=value\x00suffix"},
		{"BAD\x00NAME=value"},
		{"REPEATED=bad\x00value", "REPEATED=valid"},
	}
	if runtime.GOOS == "windows" {
		invalid = append(invalid, []string{""}, []string{"NO_SEPARATOR"}, []string{"=NO_SEPARATOR"})
	}
	for _, entries := range invalid {
		command := terminalFixture(t, "exit")
		command.Env = append(command.Env, entries...)
		process, err := term.Start(ctx, command)
		if err == nil {
			_ = process.Kill()
			_, _ = process.Wait()
			t.Fatalf("accepted invalid environment %q", entries)
		}
		if process != nil {
			t.Fatalf("failed Start returned process for environment %q", entries)
		}
	}
	// Failed starts leave the same terminal available for a valid command.
	process, err := term.Start(ctx, terminalFixture(t, "exit"))
	if err != nil {
		t.Fatal(err)
	}
	state, err := process.Wait()
	if err == nil || state == nil || state.ExitCode() != 23 {
		t.Fatalf("retry result: state=%v error=%v", state, err)
	}
}

func TestTerminalRoundTrip(t *testing.T) {
	for _, relative := range []bool{false, true} {
		t.Run(fmt.Sprintf("relativeDir=%t", relative), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			term := newTerminal(t)
			size := pty.Winsize{Rows: 40, Cols: 512}
			if err := term.Resize(size); err != nil {
				t.Fatal(err)
			}
			got, err := term.Size()
			if err != nil || got != size {
				t.Fatalf("size=%+v err=%v want %+v", got, err, size)
			}
			args := []string{"a b", `a"b`, "юникод😀", `trailing slash\`, ""}
			command := terminalFixture(t, "echo", args...)
			directory := t.TempDir()
			command.Dir = directory
			if relative {
				t.Chdir(filepath.Dir(directory))
				command.Dir = filepath.Base(directory)
			}
			process, err := term.Start(ctx, command)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
			if process.PID() <= 0 {
				t.Fatalf("invalid pid %d", process.PID())
			}
			probe := newTerminalProbe(t, term)
			if _, err := term.WriteContext(ctx, []byte("hello мир\r")); err != nil {
				t.Fatal(err)
			}
			if err := probe.expect(ctx, 0, []byte(roundTripMarker)); err != nil {
				t.Fatal(err)
			}
			// ConPTY emits screen updates. Keep the structured result off the
			// terminal and use a short marker to verify the output stream.
			data, err := os.ReadFile(filepath.Join(directory, roundTripResultFile))
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Args            []string
				Input, Dir, Env string
			}
			if err := json.Unmarshal(data, &result); err != nil {
				t.Fatalf("decode %q: %v", data, err)
			}
			if !slices.Equal(result.Args, args) || result.Input != "hello мир" || result.Env != "значение" {
				t.Fatalf("child result: %+v", result)
			}
			gotDir, err := os.Stat(result.Dir)
			if err != nil {
				t.Fatal(err)
			}
			wantDir, err := os.Stat(directory)
			if err != nil || !os.SameFile(gotDir, wantDir) {
				t.Fatalf("child working directory = %q, want %q, error=%v", result.Dir, directory, err)
			}
			if _, err := term.WriteContext(ctx, []byte("done\r")); err != nil {
				t.Fatal(err)
			}
			select {
			case <-probe.done:
				if !errors.Is(probe.err, io.EOF) {
					t.Fatalf("read end = %v, want EOF", probe.err)
				}
			case <-ctx.Done():
				t.Fatal("output did not reach EOF:", ctx.Err())
			}
			var waits sync.WaitGroup
			for range 4 {
				waits.Go(func() {
					state, err := process.Wait()
					if err != nil || state == nil || !state.Success() {
						t.Errorf("Wait: %v %v", state, err)
					}
				})
			}
			waits.Wait()
			if _, err := term.Start(ctx, command); err == nil {
				t.Fatal("second start succeeded")
			}
		})
	}
}

func TestInteractiveDialog(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	term := newTerminal(t)
	process, err := term.Start(ctx, terminalFixture(t, "dialog"))
	if err != nil {
		t.Fatal(err)
	}
	probe := newTerminalProbe(t, term)
	if err := probe.expect(ctx, 0, []byte("PROMPT>")); err != nil {
		t.Fatal(err)
	}
	mark := probe.mark()
	if _, err := io.WriteString(term, "hello\r"); err != nil {
		t.Fatal(err)
	}
	if err := probe.expect(ctx, mark, []byte("ANSWER:hello:END")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(term, "done\r"); err != nil {
		t.Fatal(err)
	}
	if _, err := process.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalCloseBeforeStart(t *testing.T) {
	term := newTerminal(t)
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	if n, err := term.Read(buf[:]); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Read after Close = %d, %v, want 0 and os.ErrClosed", n, err)
	}
	if process, err := term.Start(t.Context(), terminalFixture(t, "exit")); process != nil || !errors.Is(err, os.ErrClosed) {
		if process != nil {
			t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
		}
		t.Fatalf("Start after Close = %v, %v, want nil and os.ErrClosed", process, err)
	}
	if err := term.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

// TestTerminalCloseWithActiveRead keeps the child slave open during Close.
func TestTerminalCloseWithActiveRead(t *testing.T) {
	if testing.Short() {
		t.Skip("active-read teardown uses a subprocess and a blocking-read fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	terminal := newTerminal(t)
	process, err := terminal.Start(ctx, terminalFixture(t, "hold"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Kill(); _, _ = process.Wait() })
	probe := newTerminalProbe(t, terminal)
	if err := probe.expect(ctx, 0, []byte("PTY_READY")); err != nil {
		t.Fatal(err)
	}
	// An idle native PTY has no readiness event to signal that the next read is pending.
	select {
	case <-probe.done:
		t.Fatalf("reader ended before Close: %v", probe.err)
	case <-time.After(50 * time.Millisecond):
	}
	closed := make(chan error, 1)
	go func() { closed <- terminal.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(timeout):
		t.Fatal("Close blocked while the child kept its slave open")
	}
	select {
	case <-probe.done:
		if !errors.Is(probe.err, io.EOF) && !errors.Is(probe.err, os.ErrClosed) {
			t.Fatalf("read after Close = %v, want EOF or os.ErrClosed", probe.err)
		}
	case <-time.After(timeout):
		t.Fatal("active read remained blocked after Close")
	}
}

// TestTerminalHelperProcess runs only in an explicitly launched subprocess fixture.
func TestTerminalHelperProcess(t *testing.T) {
	mode := fixtureMode("PTY_TERMINAL_CHILD")
	if mode == "" {
		return
	}
	switch mode {
	case "echo":
		reader := bufio.NewReader(os.Stdin)
		input, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(2)
		}
		dir, err := os.Getwd()
		if err != nil {
			os.Exit(3)
		}
		data, err := json.Marshal(map[string]any{"args": flag.Args()[1:], "input": strings.TrimRight(input, "\r\n"), "dir": dir, "env": os.Getenv("PTY_TERMINAL_ENV")})
		if err != nil {
			os.Exit(4)
		}
		if err := os.WriteFile(roundTripResultFile, data, 0o600); err != nil {
			os.Exit(5)
		}
		fmt.Println(roundTripMarker)
		if line, err := reader.ReadString('\n'); err != nil || strings.TrimRight(line, "\r\n") != "done" {
			os.Exit(9)
		}
	case "interrupt":
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		if err := prepareInterruptFixture(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(87)
		}
		fmt.Println("INTERRUPT_READY")
		<-signals
		signal.Stop(signals)
		fmt.Println("INTERRUPT_RECEIVED")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	case "exit":
		os.Exit(23)
	case "hold":
		fmt.Println("PTY_READY")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	case "flood":
		fmt.Print(strings.Repeat("x", 4<<20))
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	case "burst", "conpty-burst":
		fmt.Print(strings.Repeat("x", 64<<10))
		if mode == "conpty-burst" {
			fmt.Println("\nCONPTY_BURST_DONE")
		}
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil || strings.TrimRight(line, "\r\n") != "done" {
			os.Exit(8)
		}
	case "dialog":
		reader := bufio.NewReader(os.Stdin)
		fmt.Print("PROMPT>")
		line, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(6)
		}
		fmt.Print("ANSWER:" + strings.TrimSpace(line) + ":END")
		_, _ = reader.ReadString('\n')
	case "single":
		var input [1]byte
		if _, err := io.ReadFull(os.Stdin, input[:]); err != nil {
			os.Exit(7)
		}
		fmt.Print("RECEIVED:" + string(input[:]))
		_, _ = io.ReadFull(os.Stdin, input[:])
	default:
		os.Exit(5)
	}
	os.Exit(0)
}

func ExampleOpen() {
	terminal, err := pty.Open()
	if err != nil {
		panic(err)
	}
	defer func() { _ = terminal.Close() }()
	size, err := terminal.Size()
	if err != nil {
		panic(err)
	}
	fmt.Printf("%d columns, %d rows\n", size.Cols, size.Rows)
	// Output: 80 columns, 24 rows
}

func TestOpenCloseResources(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("resource accounting uses Linux/macOS descriptor directories")
	}
	fdDir := "/proc/self/fd"
	if runtime.GOOS == "darwin" {
		fdDir = "/dev/fd"
	}
	countFDs := func() int {
		dir, err := os.Open(fdDir)
		if err != nil {
			t.Fatal(err)
		}
		// Only names are needed, not metadata for the descriptor entries.
		fds, readErr := dir.Readdirnames(-1)
		closeErr := dir.Close()
		if readErr != nil || closeErr != nil {
			t.Fatal(readErr, closeErr)
		}
		return len(fds)
	}
	// Warm up the runtime poller before measuring descriptor ownership.
	p, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	initialFDs := countFDs()
	cycles := 256
	if testing.Short() {
		cycles = 8
	}
	dir := os.Getenv("PTY_PERF_DIR")
	var samples []map[string]any
	for round := 0; round <= 4; round++ {
		if round > 0 {
			for i := 0; i < cycles; i++ {
				p, err := pty.Open()
				if err != nil {
					t.Fatal(err)
				}
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
			}
		}
		runtime.GC()
		fds := countFDs()
		if fds != initialFDs {
			t.Fatalf("descriptor leak after %d opens: before=%d after=%d", round*cycles, initialFDs, fds)
		}
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		samples = append(samples, map[string]any{"opens": round * cycles, "fds": fds, "goroutines": runtime.NumGoroutine(), "heap_alloc": stats.HeapAlloc, "heap_objects": stats.HeapObjects, "total_alloc": stats.TotalAlloc, "gc_cycles": stats.NumGC, "gc_pause_ns": stats.PauseTotalNs})
		if dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("goroutines-%d.txt", round)))
			if err != nil {
				t.Fatal(err)
			}
			err = pprof.Lookup("goroutine").WriteTo(f, 2)
			if closeErr := f.Close(); err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			if round == 0 || round == 4 {
				f, err := os.Create(filepath.Join(dir, fmt.Sprintf("heap-%d.pprof", round)))
				if err != nil {
					t.Fatal(err)
				}
				err = pprof.WriteHeapProfile(f)
				if closeErr := f.Close(); err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			}
		}
	}
	if dir != "" {
		data, err := json.MarshalIndent(samples, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "resources.json"), append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d Open/Close cycles: descriptors=%d, goroutines=%v", 4*cycles, initialFDs, samples[len(samples)-1]["goroutines"])
}

func BenchmarkOpenClose(b *testing.B) {
	for _, parallel := range []bool{false, true} {
		if !b.Run(fmt.Sprintf("parallel=%t", parallel), func(b *testing.B) {
			openAndClose := func() error {
				p, err := pty.Open()
				if err != nil {
					return err
				}
				return p.Close()
			}
			b.ReportAllocs()
			b.ResetTimer()
			if parallel {
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						if err := openAndClose(); err != nil {
							b.Error(err)
							return
						}
					}
				})
			} else {
				for i := 0; i < b.N; i++ {
					if err := openAndClose(); err != nil {
						b.Fatal(err)
					}
				}
			}
		}) {
			b.Fail()
		}
	}
}
