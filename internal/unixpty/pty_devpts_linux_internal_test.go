//go:build linux

package unixpty

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLegacyPeerUsesMastersDevpts(t *testing.T) {
	firstPath := mountTestDevpts(t, "")
	secondPath := mountTestDevpts(t, "")

	master, slave := openTestDevptsPair(t, firstPath)
	_, other := openTestDevptsPair(t, secondPath)
	want := statTestDevptsFD(t, int(slave.Fd()))
	foreign := statTestDevptsFD(t, int(other.Fd()))
	if want.Dev == foreign.Dev || want.Rdev != foreign.Rdev {
		t.Fatalf("want independent devpts mounts with the same PTY number, got %+v and %+v", want, foreign)
	}

	fd, err := openMatchingDevptsDir(secondPath, &want)
	if fd >= 0 {
		_ = unix.Close(fd)
	}
	if !errors.Is(err, unix.EXDEV) {
		t.Fatalf("lookup in foreign devpts = %v, want EXDEV", err)
	}
	fd, err = openLegacyPeer(int(master.Fd()), unix.O_RDWR|unix.O_NOCTTY)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	got := statTestDevptsFD(t, fd)
	if got.Dev != want.Dev || got.Ino != want.Ino || got.Rdev != want.Rdev {
		t.Fatalf("fallback slave = %+v, want %+v", got, want)
	}

	// A bind mount can replace the matching number with another slave inode.
	target := filepath.Join(firstPath, "0")
	if err := unix.Mount(filepath.Join(secondPath, "0"), target, "", unix.MS_BIND, ""); err != nil {
		t.Fatalf("substitute foreign slave: %v", err)
	}
	t.Cleanup(func() {
		if err := unix.Unmount(target, 0); err != nil {
			t.Errorf("unmount foreign slave: %v", err)
		}
	})
	fd, err = openLegacyPeer(int(master.Fd()), unix.O_RDWR|unix.O_NOCTTY)
	if fd >= 0 {
		_ = unix.Close(fd)
	}
	if !errors.Is(err, unix.EXDEV) {
		t.Fatalf("fallback with a foreign slave at the matching path = %v, want EXDEV", err)
	}
}

func TestLegacyPTYReallocatesStandalonePtmx(t *testing.T) {
	path := mountTestDevpts(t, ",max=1")
	original := openTestStandalonePtmx(t, path)
	originalStat := statTestDevptsFD(t, int(original.Fd()))

	master, slave, err := replaceStandalonePTY(original)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()

	if err := master.SetDeadline(time.Now()); err != nil {
		t.Fatalf("replacement master does not support deadlines: %v", err)
	}
	var b [1]byte
	if n, err := master.Read(b[:]); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read from replacement master = %d, %v, want 0, deadline exceeded", n, err)
	}

	masterStat := statTestDevptsFD(t, int(master.Fd()))
	slaveStat := statTestDevptsFD(t, int(slave.Fd()))
	if masterStat.Dev == originalStat.Dev || masterStat.Dev != slaveStat.Dev {
		t.Fatalf("master and slave must come from the same devpts, got devices %d/%d (standalone ptmx on %d)", masterStat.Dev, slaveStat.Dev, originalStat.Dev)
	}
}

func TestLegacyPTYRejectsUnlinkedStandalonePtmx(t *testing.T) {
	path := mountTestDevpts(t, "")
	original := openTestStandalonePtmx(t, path)
	if err := os.Remove(original.Name()); err != nil {
		t.Fatal(err)
	}

	master, slave, err := replaceStandalonePTY(original)
	if err == nil {
		_ = slave.Close()
		_ = master.Close()
		t.Fatal("allocated a replacement from an unverified ptmx path")
	}
}

func openTestStandalonePtmx(t *testing.T, path string) *os.File {
	t.Helper()
	node := filepath.Join(filepath.Dir(path), "ptmx")
	if err := unix.Mknod(node, unix.S_IFCHR|0o600, int(unix.Mkdev(ptmxMajor, ptmxMinor))); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skipf("create standalone ptmx: %v", err)
		}
		t.Fatal(err)
	}
	master, err := os.OpenFile(node, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	return master
}

func mountTestDevpts(t *testing.T, extraOptions string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pts")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("devpts", path, "devpts", unix.MS_NOSUID, "newinstance,ptmxmode=0666,mode=0600"+extraOptions); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skipf("mount isolated devpts: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := unix.Unmount(path, 0); err != nil {
			t.Errorf("unmount devpts: %v", err)
		}
	})
	return path
}

func openTestDevptsPair(t *testing.T, path string) (*os.File, *os.File) {
	t.Helper()
	master, slave, err := openDevptsPair(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close(); _ = master.Close() })
	return master, slave
}

func statTestDevptsFD(t *testing.T, fd int) unix.Stat_t {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		t.Fatal(err)
	}
	return stat
}
