//go:build !unix

package main

import "os/exec"

func configureAgentProcess(cmd *exec.Cmd) {
	cmd.WaitDelay = agentExitGrace
}
