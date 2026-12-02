package main

import (
	"os/exec"
	"strconv"
)

// stopsWithChildren makes stopping cmd stop the processes it starts too, such
// as the test binary under `go test` and the test host under `dotnet test`.
func stopsWithChildren(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
}
