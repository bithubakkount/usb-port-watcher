package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const (
	serviceName = "com.usbguard.daemon"
	plistPath   = "/Library/LaunchDaemons/com.usbguard.daemon.plist"
	installDir  = "/usr/local/bin"
	binaryName  = "usbguard"
)

// InstallService installs the launchd service
func InstallService() error {
	// Check if running as root
	if os.Geteuid() != 0 {
		return fmt.Errorf("must run as root to install service")
	}

	// Ensure binary exists in install location
	binaryPath := filepath.Join(installDir, binaryName)
	if _, err := os.Stat(binaryPath); os.IsNotExist(err) {
		return fmt.Errorf("binary not found at %s, please run 'go build -o usbguard .' and 'sudo cp usbguard %s' first", binaryPath, binaryPath)
	}

	// Create plist file
	plistContent := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>--config</string>
        <string>/etc/usbguard/config.yaml</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>UserName</key>
    <string>root</string>
    <key>StandardOutPath</key>
    <string>/var/log/usbguard/stdout.log</string>
    <key>StandardErrorPath</key>
    <string>/var/log/usbguard/stderr.log</string>
    <key>ProcessType</key>
    <string>Background</string>
</dict>
</plist>`, serviceName, binaryPath)

	if err := os.WriteFile(plistPath, []byte(plistContent), 0644); err != nil {
		return fmt.Errorf("failed to write plist: %v", err)
	}

	// Load the service
	cmd := exec.Command("launchctl", "load", "-w", plistPath)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to load service: %v", err)
	}

	// Start the service
	cmd = exec.Command("launchctl", "start", serviceName)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to start service: %v", err)
	}

	return nil
}

// UninstallService removes the launchd service
func UninstallService() error {
	// Check if running as root
	if os.Geteuid() != 0 {
		return fmt.Errorf("must run as root to uninstall service")
	}

	// Stop the service
	cmd := exec.Command("launchctl", "stop", serviceName)
	_ = cmd.Run() // Ignore error if not running

	// Unload the service
	cmd = exec.Command("launchctl", "unload", "-w", plistPath)
	if err := cmd.Run(); err != nil {
		// Try without -w flag
		cmd = exec.Command("launchctl", "unload", plistPath)
		_ = cmd.Run()
	}

	// Remove plist file
	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove plist: %v", err)
	}

	return nil
}
