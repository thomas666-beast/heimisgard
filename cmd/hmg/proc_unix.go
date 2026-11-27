//go:build unix

package main

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// pidAlive also checks the process really is a heimisgard binary,
// so a recycled PID after a reboot is never mistaken for ours.
func pidAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil && err != syscall.EPERM {
		return false
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return false
	}
	s := string(out)
	return strings.Contains(s, "heimisgard-") && !strings.Contains(s, "<defunct>")
}

func terminate(pid int) { syscall.Kill(pid, syscall.SIGTERM) }
func forceKill(pid int) { syscall.Kill(pid, syscall.SIGKILL) }
