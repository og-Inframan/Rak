//go:build unix

package twa

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup puts Gradle in a process group of its own, so the build's end,
// its time running out or its caller going away kills every process it started:
// the single-use daemon Gradle forks for the build's JVM settings among them.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
