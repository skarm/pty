package pty_test

import (
	"bufio"
	"testing"
	"time"

	"github.com/skarm/pty"
)

// TestDarwinUTF8Erase checks that canonical erase removes a complete UTF-8 rune.
func TestDarwinUTF8Erase(t *testing.T) {
	for _, character := range []string{"a", "я", "明", "😀"} {
		t.Run(character, func(t *testing.T) {
			master := newTerminal(t)
			_, slave := pty.NativeFiles(master)
			if err := slave.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			input := "A" + character + "\x7f\n"
			if n, err := master.Write([]byte(input)); err != nil || n != len(input) {
				t.Fatalf("write canonical input: n=%d err=%v", n, err)
			}
			got, err := bufio.NewReader(slave).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if got != "A\n" {
				t.Fatalf("canonical erase: got %q (% x), want %q", got, got, "A\n")
			}
		})
	}
}
