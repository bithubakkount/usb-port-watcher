package main

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// Absolute paths, so a root service never picks up a tool from an unexpected PATH.
const (
	binIOReg     = "/usr/sbin/ioreg"
	binDiskutil  = "/usr/sbin/diskutil"
	binMount     = "/sbin/mount"
	binStat      = "/usr/bin/stat"
	binLaunchctl = "/bin/launchctl"
	binSudo      = "/usr/bin/sudo"
	binOsascript = "/usr/bin/osascript"
)

// Runner runs an external command and returns its standard output.
// Tests replace it with a simulated Mac.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	// SIGTERM lets sudo pass the signal on, so an open dialog closes too.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	return cmd.Output()
}
