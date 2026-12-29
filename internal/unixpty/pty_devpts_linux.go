package unixpty

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	devptsPath = "/dev/pts"
	ptmxPath   = "/dev/ptmx"
	// Linux device numbers for the Unix98 multiplexor and slave devices.
	ptmxMajor      = 5
	ptmxMinor      = 2
	devptsPTYMajor = 136
)

// Without TIOCGPTPEER, a standalone ptmx node does not identify its devpts superblock.
var errStandalonePTMX = errors.New("pty: Linux PTY master is outside devpts")

func replaceStandalonePTY(master *os.File) (pty, tty *os.File, err error) {
	path := ptmxPath

	if err := control(master, func(fd int) error {
		if name, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); err == nil && filepath.IsAbs(name) {
			path = name
		}

		return nil
	}); err != nil {
		return nil, nil, err
	}

	original, err := master.Stat()
	if err != nil {
		return nil, nil, fmt.Errorf("pty: stat standalone Linux PTY master: %w", err)
	}

	node, err := os.Lstat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("pty: locate standalone Linux PTY master: %w", err)
	}

	if !os.SameFile(original, node) {
		return nil, nil, fmt.Errorf("pty: locate standalone Linux PTY master: %w", unix.EXDEV)
	}

	// Release the probe before allocating the replacement from the sibling mount.
	if err := master.Close(); err != nil {
		return nil, nil, fmt.Errorf("pty: close standalone Linux PTY master: %w", err)
	}

	return openDevptsPair(filepath.Join(filepath.Dir(path), "pts"))
}

func openDevptsPair(path string) (pty, tty *os.File, err error) {
	dir, mount, err := openDevptsDir(path)
	if err != nil {
		return nil, nil, fmt.Errorf("pty: open Linux devpts mount: %w", err)
	}
	defer func() { _ = unix.Close(dir) }()

	// os.NewFile registers the master with the runtime poller when it is nonblocking.
	masterFD, err := openDevptsNode(dir, "ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, &mount, unix.Mkdev(ptmxMajor, ptmxMinor))
	if err != nil {
		return nil, nil, fmt.Errorf("pty: open ptmx inside Linux devpts: %w", err)
	}

	master := os.NewFile(uintptr(masterFD), "pty master") // #nosec G115 -- The descriptor was opened successfully.

	defer func() {
		if err != nil {
			_ = master.Close()
		}
	}()

	if err := requirePollableMaster(master); err != nil {
		return nil, nil, err
	}

	if err := unlockpt(master); err != nil {
		return nil, nil, err
	}

	slaveFD, err := openDevptsSlave(masterFD, dir, unix.O_RDWR|unix.O_NOCTTY, &mount)
	if err != nil {
		return nil, nil, fmt.Errorf("pty: open Linux PTY peer in devpts: %w", err)
	}

	return master, os.NewFile(uintptr(slaveFD), "pty slave"), nil // #nosec G115 -- The descriptor was opened successfully.
}

func openLegacyPeer(masterFD, flags int) (int, error) {
	var master unix.Stat_t
	if err := unix.Fstat(masterFD, &master); err != nil {
		return -1, err
	}

	dir, err := openMatchingDevptsDir(devptsPath, &master)
	if err != nil {
		var fs unix.Statfs_t
		if statErr := unix.Fstatfs(masterFD, &fs); statErr != nil {
			return -1, statErr
		}

		if fs.Type != unix.DEVPTS_SUPER_MAGIC {
			return -1, errStandalonePTMX
		}

		// A master opened through a different devpts mount can have the same
		// PTY number. The procfs name only supplies another candidate directory.
		name, pathErr := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", masterFD))
		if pathErr != nil || !filepath.IsAbs(name) {
			return -1, errors.Join(err, pathErr)
		}

		dir, err = openMatchingDevptsDir(filepath.Dir(name), &master)
		if err != nil {
			return -1, err
		}
	}
	defer func() { _ = unix.Close(dir) }()

	return openDevptsSlave(masterFD, dir, flags, &master)
}

func openMatchingDevptsDir(path string, master *unix.Stat_t) (int, error) {
	dir, mount, err := openDevptsDir(path)
	if err != nil {
		return -1, err
	}

	if mount.Dev != master.Dev {
		_ = unix.Close(dir)

		return -1, unix.EXDEV
	}

	return dir, nil
}

func openDevptsDir(path string) (_ int, stat unix.Stat_t, err error) {
	dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, stat, err
	}
	defer func() {
		if err != nil {
			_ = unix.Close(dir)
		}
	}()

	var fs unix.Statfs_t
	if err := unix.Fstatfs(dir, &fs); err != nil {
		return -1, stat, err
	}

	if fs.Type != unix.DEVPTS_SUPER_MAGIC {
		return -1, stat, unix.EXDEV
	}

	if err := unix.Fstat(dir, &stat); err != nil {
		return -1, stat, err
	}

	return dir, stat, nil
}

func openDevptsSlave(masterFD, dir, flags int, mount *unix.Stat_t) (int, error) {
	// TIOCGPTN writes an unsigned int, including on 64-bit kernels.
	var number uint32
	if err := ioctlInner(uintptr(masterFD), unix.TIOCGPTN, unsafe.Pointer(&number)); err != nil { // #nosec G103 G115 -- Live uint32 storage and a pinned descriptor.
		return -1, err
	}

	return openDevptsNode(dir, strconv.FormatUint(uint64(number), 10), flags, mount, unix.Mkdev(devptsPTYMajor, number))
}

func openDevptsNode(dir int, name string, flags int, mount *unix.Stat_t, device uint64) (_ int, err error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, err
	}

	if !matchesDevptsNode(&stat, mount, device) {
		return -1, unix.EXDEV
	}

	fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	defer func() {
		if err != nil {
			_ = unix.Close(fd)
		}
	}()

	// Recheck the opened descriptor in case a mount changed after Fstatat.
	if err := unix.Fstat(fd, &stat); err != nil {
		return -1, err
	}

	if !matchesDevptsNode(&stat, mount, device) {
		return -1, unix.EXDEV
	}

	if flags&(unix.O_PATH|unix.O_NONBLOCK) == 0 {
		if err := unix.SetNonblock(fd, false); err != nil {
			return -1, err
		}
	}

	return fd, nil
}

func matchesDevptsNode(stat, mount *unix.Stat_t, device uint64) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFCHR && stat.Dev == mount.Dev && equalDeviceNumber(stat.Rdev, device)
}

// Rdev is uint32 on Linux MIPS and uint64 on other Linux targets.
func equalDeviceNumber[T ~uint32 | ~uint64](actual T, expected uint64) bool {
	return uint64(actual) == expected
}
