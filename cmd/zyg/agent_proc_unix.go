//go:build unix

package main

import (
	"errors"
	"os/exec"
	"syscall"
)

// configureAgentProcess isolates the agent subprocess in its own process group so
// cancellation terminates the entire process tree and WaitDelay prevents hanging on
// inherited stdio descriptors.
func configureAgentProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = agentExitGrace
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}
