package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	configPath := flag.String("config", "/etc/usbguard/config.yaml", "Path to config file")
	install := flag.Bool("install", false, "Install as launchd service")
	uninstall := flag.Bool("uninstall", false, "Remove launchd service and stop")
	list := flag.Bool("list", false, "Show connected USB devices and exit; changes nothing")
	flag.Bool("foreground", false, "Accepted for compatibility; it always runs in the foreground")
	flag.Parse()

	switch {
	case *install:
		if err := InstallService(); err != nil {
			log.Fatalf("Failed to install service: %v", err)
		}
		fmt.Println("USBGuard service installed successfully")
	case *uninstall:
		if err := UninstallService(); err != nil {
			log.Fatalf("Failed to uninstall service: %v", err)
		}
		fmt.Println("USBGuard service uninstalled successfully")
	case *list:
		if err := printDevices(execRunner{}); err != nil {
			log.Fatal(err)
		}
	default:
		run(*configPath)
	}
}

func run(configPath string) {
	if os.Geteuid() != 0 {
		log.Fatal("USBGuard must run as root to block drives. To only list devices, use -list")
	}
	logFile, err := os.OpenFile("/var/log/usbguard.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		log.Printf("Warning: Cannot open log file: %v", err)
	} else {
		defer logFile.Close()
		log.SetOutput(logFile)
	}

	config := LoadConfig(configPath)
	auth, err := NewAuthManager(config.AuthDBPath)
	if err != nil {
		log.Fatalf("Failed to open the approved devices: %v", err)
	}
	monitor := NewUSBMonitor(auth, config, execRunner{})
	monitor.Start()
	log.Println("USBGuard started")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	monitor.Stop()
	log.Println("USBGuard stopped")
}

func printDevices(r Runner) error {
	ctx := context.Background()
	devices, err := listUSBDevices(ctx, r)
	if err != nil {
		return err
	}
	mounts, err := listMounts(ctx, r)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		fmt.Println("No USB devices found.")
	}
	for _, d := range devices {
		fmt.Printf("%s  %s\n", d.Model(), d.Name())
		fmt.Printf("    serial %q, location 0x%08x, speed %s\n", d.SerialNumber, d.LocationID, d.Speed)
		for _, k := range d.Disks {
			fmt.Printf("    %s, %.1f GB\n", k.Name, float64(k.Size)/1e9)
		}
		for _, m := range mountsOf(d, mounts) {
			fmt.Printf("    mounted at %s\n", m.Path)
		}
	}
	return nil
}
