package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

var (
	configPath = flag.String("config", "/etc/usbguard/config.yaml", "Path to config file")
	install    = flag.Bool("install", false, "Install as launchd service")
	uninstall  = flag.Bool("uninstall", false, "Remove launchd service and stop")
	// foreground flag is accepted but ignored (always foreground)
	foreground = flag.Bool("foreground", false, "Run in foreground (default)")
)

func main() {
	flag.Parse()

	if *install {
		if err := InstallService(); err != nil {
			log.Fatalf("Failed to install service: %v", err)
		}
		fmt.Println("USBGuard service installed successfully")
		return
	}

	if *uninstall {
		if err := UninstallService(); err != nil {
			log.Fatalf("Failed to uninstall service: %v", err)
		}
		fmt.Println("USBGuard service uninstalled successfully")
		return
	}

	// Setup logging
	logFile, err := os.OpenFile("/var/log/usbguard.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		log.Printf("Warning: Cannot open log file: %v", err)
	} else {
		defer logFile.Close()
		log.SetOutput(logFile)
	}

	log.Println("USBGuard starting...")

	config, err := LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	authMgr, err := NewAuthManager(config.AuthDBPath)
	if err != nil {
		log.Fatalf("Failed to initialize auth manager: %v", err)
	}

	monitor, err := NewUSBMonitor(authMgr, config)
	if err != nil {
		log.Fatalf("Failed to initialize USB monitor: %v", err)
	}

	if err := monitor.Start(); err != nil {
		log.Fatalf("Failed to start USB monitor: %v", err)
	}
	defer monitor.Stop()

	log.Println("USBGuard running successfully")
	log.Println("Monitoring USB devices...")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan
	log.Println("USBGuard shutting down...")
}
