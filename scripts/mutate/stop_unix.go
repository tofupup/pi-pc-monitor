//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

// stopsWithChildren makes stopping cmd stop the processes it starts too, such
// as the test binary under `go test` and the test host under `dotnet test`.
func stopsWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
