//go:build unix

package serverObj

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Shell helpers commonly have a child holding stdout open. Give the helper
// its own process group so cancellation also reaps that work.
func configurePluginProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
