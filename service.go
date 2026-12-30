package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	serviceTarget = "system/com.usbguard.daemon"
	plistPath     = "/Library/LaunchDaemons/com.usbguard.daemon.plist"
	binaryPath    = "/usr/local/bin/usbguard" // also in the plist
)

//go:embed com.usbguard.daemon.plist
var servicePlist []byte

// InstallService installs the launchd service, or restarts it with the new
// binary when it is already installed.
func InstallService() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root to install service")
	}
	if _, err := os.Stat(binaryPath); err != nil {
		return fmt.Errorf("binary not found, run install.sh first: %w", err)
	}
	if err := os.MkdirAll("/var/log/usbguard", 0755); err != nil {
		return err
	}
	if err := stopService(); err != nil {
		return err
	}
	if err := os.WriteFile(plistPath, servicePlist, 0644); err != nil {
		return fmt.Errorf("failed to write plist: %w", err)
	}
	_ = launchctl("enable", serviceTarget) // in case it was disabled before
	return launchctl("bootstrap", "system", plistPath)
}

// UninstallService stops and removes the launchd service.
func UninstallService() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root to uninstall service")
	}
	if err := stopService(); err != nil {
		return err
	}
	if err := os.Remove(plistPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to remove plist: %w", err)
	}
	return nil
}

func serviceLoaded() bool { return launchctl("print", serviceTarget) == nil }

// stopService unloads the service and waits, because launchd finishes later.
func stopService() error {
	if !serviceLoaded() {
		return nil
	}
	err := launchctl("bootout", serviceTarget)
	for i := 0; i < 50; i++ {
		if !serviceLoaded() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("service did not stop: %v", err)
}

func launchctl(args ...string) error {
	out, err := exec.Command(binLaunchctl, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
