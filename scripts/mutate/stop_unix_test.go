//go:build unix

package main

import (
	"errors"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAHungCommandIsStoppedWithItsChildren(t *testing.T) {
	defer func(h, g time.Duration) { hangAfter, grace = h, g }(hangAfter, grace)
	hangAfter, grace = 0, time.Second

	o, err := command(t.TempDir(), "sh", "-c", "sleep 60 & echo $!; wait")

	if !errors.Is(err, errHung) {
		t.Fatalf("error %v; want it hung", err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(o))
	if err != nil {
		t.Fatalf("no child's pid in %q", o)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(child, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			syscall.Kill(child, syscall.SIGKILL)
			t.Fatal("the child is still running")
		}
	}
}
