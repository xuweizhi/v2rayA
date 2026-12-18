//go:build !unix

package serverObj

import "os/exec"

// CommandContext cancels the direct child. WaitDelay bounds pipe cleanup.
func configurePluginProcess(*exec.Cmd) {}
