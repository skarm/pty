package pty

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

func startConsoleProcess(ctx context.Context, console windows.Handle, command Command) (*os.Process, error) {
	//nolint:noctx // Process owns context cancellation; this Cmd is used only for path/environment preparation.
	cmd := exec.Command(command.Path, command.Args...) // #nosec G204 -- Starting the caller-specified executable is the API contract.

	cmd.Dir, cmd.Env = command.Dir, command.Env
	if cmd.Err != nil {
		return nil, cmd.Err
	}

	path := cmd.Path
	if !filepath.IsAbs(path) {
		if volume := filepath.VolumeName(path); volume != "" || strings.HasPrefix(path, `\`) || strings.HasPrefix(path, "/") {
			return nil, errors.New("pty: drive-relative Windows executable paths require an absolute path")
		}

		path = filepath.Join(command.Dir, path)
	}

	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	if !hasExecutableExtension(path) {
		path, err = exec.LookPath(path)
		if err != nil {
			return nil, err
		}
	}

	// CreateProcess can dispatch batch files through cmd.exe, which uses
	// different argument parsing from ComposeCommandLine.
	switch strings.ToLower(filepath.Ext(strings.TrimRight(path, " ."))) {
	case ".bat", ".cmd":
		return nil, fmt.Errorf("pty: Windows batch targets require an explicit command interpreter: %w", ErrUnsupported)
	}

	application, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}

	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{command.Path}, command.Args...)))
	if err != nil {
		return nil, err
	}

	var directory *uint16

	if command.Dir != "" {
		dir, err := filepath.Abs(command.Dir)
		if err != nil {
			return nil, err
		}

		directory, err = windows.UTF16PtrFromString(dir)
		if err != nil {
			return nil, err
		}
	}

	// Environ drops empty entries, so reject them before normalization.
	if slices.Contains(command.Env, "") {
		return nil, errors.New("pty: environment entry must contain a name and '='")
	}

	environment, err := consoleEnvironment(cmd.Environ())
	if err != nil {
		return nil, err
	}

	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attributes.Delete()
	// PSEUDOCONSOLE takes the native HPCON value itself, unlike HANDLE_LIST.
	// This is a native pointer-sized token, not a pointer into the Go heap.
	if err := attachConsole(attributes, console); err != nil {
		return nil, err
	}

	startup := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	// Null explicit standard handles let ConPTY supply its own. Otherwise
	// Windows can duplicate redirected parent handles despite inherit=false.
	startup.Flags = windows.STARTF_USESTDHANDLES

	var info windows.ProcessInformation
	// Adopt the process before resuming so a fast child cannot exit before
	// os.FindProcess acquires its own process handle. No handles are inherited.
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := windows.CreateProcess(application, line, nil, nil, false, flags, &environment[0], directory, &startup.StartupInfo, &info); err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(info.Process) }()
	defer func() { _ = windows.CloseHandle(info.Thread) }()

	process, err := os.FindProcess(int(info.ProcessId))
	if err != nil {
		return nil, abortConsoleProcess(info.Process, err)
	}

	if _, err := windows.ResumeThread(info.Thread); err != nil {
		return nil, errors.Join(abortConsoleProcess(info.Process, err), process.Release())
	}

	return process, nil
}

// abortConsoleProcess uses the handle returned by CreateProcess to roll back a launch.
func abortConsoleProcess(handle windows.Handle, startErr error) error {
	if err := windows.TerminateProcess(handle, 1); err != nil {
		return errors.Join(startErr, os.NewSyscallError("TerminateProcess", err))
	}

	result, err := windows.WaitForSingleObject(handle, windows.INFINITE)
	if err != nil {
		return errors.Join(startErr, os.NewSyscallError("WaitForSingleObject", err))
	}

	if result != windows.WAIT_OBJECT_0 {
		return errors.Join(startErr, fmt.Errorf("pty: waiting for aborted process returned status %#x", result))
	}

	return startErr
}

func consoleEnvironment(env []string) ([]uint16, error) {
	if len(env) == 0 {
		return []uint16{0, 0}, nil
	}

	type entry struct {
		units, key []uint16
		asciiKey   string
	}

	entries := make([]entry, len(env))
	capacity := 1

	var ordinal *windows.LazyProc

	for i, value := range env {
		// Go's Windows environment strings can contain unpaired UTF-16 surrogates.
		units, err := windows.UTF16FromString(value)
		if err != nil {
			return nil, errors.New("pty: environment contains NUL")
		}

		name := consoleEnvironmentKey(value)
		if name == "" {
			return nil, errors.New("pty: environment entry must contain a name and '='")
		}

		// Start at index one to preserve the leading '=' in drive-directory keys.
		keyEnd := 1 + slices.Index(units[1:], '=')
		entries[i] = entry{units: units, key: units[:keyEnd]}
		capacity += len(units)

		if strings.IndexFunc(name, func(r rune) bool { return r > unicode.MaxASCII }) == -1 {
			entries[i].asciiKey = strings.ToUpper(name)
		} else if ordinal == nil {
			ordinal = windows.NewLazySystemDLL("kernel32.dll").NewProc("CompareStringOrdinal")
			if err := ordinal.Find(); err != nil {
				return nil, err
			}
		}
	}

	var compareErr error

	slices.SortFunc(entries, func(a, b entry) int {
		if a.asciiKey != "" && b.asciiKey != "" {
			return strings.Compare(a.asciiKey, b.asciiKey)
		}

		result, err := compareConsoleEnvironmentNames(ordinal, a.key, b.key)
		if err != nil && compareErr == nil {
			compareErr = err
		}

		return result
	})

	if compareErr != nil {
		return nil, compareErr
	}

	block := make([]uint16, 0, capacity)
	for _, entry := range entries {
		block = append(block, entry.units...)
	}

	return append(block, 0), nil
}

func compareConsoleEnvironmentNames(ordinal *windows.LazyProc, a, b []uint16) (int, error) {
	// The native comparison uses the OS uppercase table in UTF-16 ordinal order.
	// Pass explicit key lengths because the buffers also contain '=' and values.
	const ignoreCase = 1

	// #nosec G103 -- The UTF-16 slices are live across the synchronous comparison.
	result, _, err := ordinal.Call(uintptr(unsafe.Pointer(&a[0])), uintptr(len(a)),
		uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), ignoreCase)
	switch result {
	case 1:
		return -1, nil
	case 2:
		return 0, nil
	case 3:
		return 1, nil
	default:
		return 0, os.NewSyscallError("CompareStringOrdinal", err)
	}
}

// consoleEnvironmentKey keeps the leading '=' of Windows drive-directory keys.
func consoleEnvironmentKey(entry string) string {
	start := 0
	if strings.HasPrefix(entry, "=") {
		start = 1
	}

	end := strings.IndexByte(entry[start:], '=')
	if end < 1 {
		return ""
	}

	return entry[:start+end]
}

func attachConsole(attributes *windows.ProcThreadAttributeListContainer, console windows.Handle) error {
	// lpValue is HPCON itself here, not the address of a Go HANDLE variable.
	// Pass the native token as uintptr to avoid treating it as a Go pointer.
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")

	result, _, err := proc.Call(uintptr(unsafe.Pointer(attributes.List())), 0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, uintptr(console), unsafe.Sizeof(console), 0, 0) // #nosec G103 -- Native attribute-list allocation remains valid until Delete.
	if result == 0 {
		return os.NewSyscallError("UpdateProcThreadAttribute", err)
	}

	return nil
}

// Like os/exec's lookExtensions, treat a recognized extension as final.
// LookPath alone may append another extension when the named file is missing.
func hasExecutableExtension(path string) bool {
	ext := filepath.Ext(path)
	if ext == "" {
		return false
	}

	extensions := os.Getenv("PATHEXT")
	if extensions == "" {
		extensions = ".COM;.EXE;.BAT;.CMD"
	}

	for candidate := range strings.SplitSeq(extensions, ";") {
		if candidate != "" && strings.EqualFold(ext, "."+strings.TrimPrefix(candidate, ".")) {
			return true
		}
	}

	return false
}
