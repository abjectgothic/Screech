package main

import (
	"os/exec"
	"syscall"
)

// Explorer needs its own quoting, so the command line is written by hand.
func revealWindows(p string) {
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	_ = c.Start()
}
