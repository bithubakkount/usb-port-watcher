package main

import (
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// USBDeviceInfo contains detailed information about a USB device
type USBDeviceInfo struct {
	Port         int
	PortPath     string
	VendorID     string
	ProductID    string
	VendorName   string
	ProductName  string
	SerialNumber string
	DeviceClass  string
	IsHub        bool
	MountPoint   string
	Capacity     uint64 // bytes
	Manufacturer string
	Speed        string
	LocationID   string
	BusPower     string
	ExtraInfo    map[string]string
}

// USBMonitor watches for USB devices
type USBMonitor struct {
	authMgr  *AuthManager
	config   *Config
	mu       sync.RWMutex
	devices  map[string]*USBDeviceInfo
	stopChan chan struct{}
}

// NewUSBMonitor creates a new USB monitor
func NewUSBMonitor(authMgr *AuthManager, config *Config) (*USBMonitor, error) {
	return &USBMonitor{
		authMgr:  authMgr,
		config:   config,
		devices:  make(map[string]*USBDeviceInfo),
		stopChan: make(chan struct{}),
	}, nil
}

// Start begins monitoring USB devices
func (m *USBMonitor) Start() error {
	go m.monitorLoop()
	return nil
}

// Stop stops monitoring
func (m *USBMonitor) Stop() {
	close(m.stopChan)
}

// monitorLoop continuously watches for USB devices
func (m *USBMonitor) monitorLoop() {
	ticker := time.NewTicker(time.Duration(m.config.ScanInterval) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopChan:
			return
		case <-ticker.C:
			m.scanDevices()
		}
	}
}

// scanDevices enumerates all USB devices using ioreg (more reliable)
func (m *USBMonitor) scanDevices() {
	devices := m.getUSBDevicesFromIOReg()

	currentDevices := make(map[string]bool)

	for _, info := range devices {
		deviceID := fmt.Sprintf("%s:%s-loc%s", info.VendorID, info.ProductID, info.LocationID)
		currentDevices[deviceID] = true

		// Check if device is new
		m.mu.RLock()
		_, exists := m.devices[deviceID]
		m.mu.RUnlock()

		if !exists {
			log.Printf("New USB device detected: %s %s", info.VendorName, info.ProductName)
			go m.handleNewDevice(info)
		}

		m.mu.Lock()
		m.devices[deviceID] = info
		m.mu.Unlock()
	}

	// Remove devices that are no longer connected
	m.mu.Lock()
	for id := range m.devices {
		if !currentDevices[id] {
			log.Printf("USB device removed: %s", id)
			delete(m.devices, id)
		}
	}
	m.mu.Unlock()
}

// getUSBDevicesFromIOReg retrieves USB device information using ioreg
func (m *USBMonitor) getUSBDevicesFromIOReg() []*USBDeviceInfo {
	cmd := exec.Command("ioreg", "-p", "IOUSB", "-l")
	output, err := cmd.Output()
	if err != nil {
		log.Printf("Failed to run ioreg: %v", err)
		return nil
	}

	return m.parseIORegOutput(string(output))
}

// parseIORegOutput parses the output from ioreg command
func (m *USBMonitor) parseIORegOutput(output string) []*USBDeviceInfo {
	var devices []*USBDeviceInfo
	var currentDevice *USBDeviceInfo

	lines := strings.Split(output, "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)

		// Look for USB device entries (they start with +-o and contain IOService)
		if strings.Contains(line, "+-o") && strings.Contains(line, "@") {
			// Save previous device if exists
			if currentDevice != nil && currentDevice.ProductName != "" {
				devices = append(devices, currentDevice)
			}
			currentDevice = &USBDeviceInfo{
				ExtraInfo: make(map[string]string),
			}
			continue
		}

		if currentDevice == nil {
			continue
		}

		// Parse USB properties
		if strings.Contains(line, "\"USB Product Name\"") {
			value := extractQuotedValue(line)
			if value != "" {
				currentDevice.ProductName = value
				// Check if it's a hub
				if strings.Contains(strings.ToLower(value), "hub") {
					currentDevice.IsHub = true
				}
			}
		} else if strings.Contains(line, "\"USB Vendor Name\"") {
			value := extractQuotedValue(line)
			if value != "" {
				currentDevice.VendorName = value
				currentDevice.Manufacturer = value
			}
		} else if strings.Contains(line, "\"USB Serial Number\"") {
			value := extractQuotedValue(line)
			if value != "" {
				currentDevice.SerialNumber = value
			}
		} else if strings.Contains(line, "\"idVendor\"") {
			value := extractHexValue(line)
			if value != "" {
				currentDevice.VendorID = value
			}
		} else if strings.Contains(line, "\"idProduct\"") {
			value := extractHexValue(line)
			if value != "" {
				currentDevice.ProductID = value
			}
		} else if strings.Contains(line, "\"locationID\"") {
			value := extractHexValue(line)
			if value != "" {
				currentDevice.LocationID = value
			}
		} else if strings.Contains(line, "\"PortNum\"") {
			value := extractNumberValue(line)
			if value != "" {
				fmt.Sscanf(value, "%d", &currentDevice.Port)
			}
		} else if strings.Contains(line, "\"Speed\"") {
			value := extractNumberValue(line)
			if value != "" {
				speed, _ := strconv.Atoi(value)
				switch speed {
				case 1:
					currentDevice.Speed = "1.5 Mb/s (Low Speed)"
				case 2:
					currentDevice.Speed = "12 Mb/s (Full Speed)"
				case 3:
					currentDevice.Speed = "480 Mb/s (High Speed)"
				case 4:
					currentDevice.Speed = "5 Gb/s (SuperSpeed)"
				case 5:
					currentDevice.Speed = "10 Gb/s (SuperSpeed+)"
				default:
					currentDevice.Speed = fmt.Sprintf("%d Mb/s", speed)
				}
			}
		}
	}

	// Add the last device
	if currentDevice != nil && currentDevice.ProductName != "" {
		devices = append(devices, currentDevice)
	}

	// Get storage device info
	m.addStorageInfo(devices)

	return devices
}

// extractQuotedValue extracts a quoted string value from a line
func extractQuotedValue(line string) string {
	start := strings.Index(line, "\"")
	if start == -1 {
		return ""
	}
	end := strings.LastIndex(line, "\"")
	if end <= start {
		return ""
	}
	return line[start+1 : end]
}

// extractHexValue extracts a hex value from a line
func extractHexValue(line string) string {
	parts := strings.Split(line, "=")
	if len(parts) < 2 {
		return ""
	}
	value := strings.TrimSpace(parts[1])
	value = strings.TrimPrefix(value, "0x")
	value = strings.TrimPrefix(value, "\"")
	value = strings.TrimSuffix(value, "\"")
	return value
}

// extractNumberValue extracts a numeric value from a line
func extractNumberValue(line string) string {
	parts := strings.Split(line, "=")
	if len(parts) < 2 {
		return ""
	}
	value := strings.TrimSpace(parts[1])
	value = strings.TrimPrefix(value, "\"")
	value = strings.TrimSuffix(value, "\"")
	return value
}

// extractXMLString extracts a string from an XML element
func extractXMLString(line string) string {
	start := strings.Index(line, ">")
	if start == -1 {
		return ""
	}
	end := strings.LastIndex(line, "<")
	if end <= start {
		return ""
	}
	return line[start+1 : end]
}

// addStorageInfo adds storage device information from diskutil
func (m *USBMonitor) addStorageInfo(devices []*USBDeviceInfo) {
	// Get external disks
	cmd := exec.Command("diskutil", "list", "external")
	output, err := cmd.Output()
	if err != nil {
		return
	}

	// Parse diskutil output to find mount points
	lines := strings.Split(string(output), "\n")
	for _, device := range devices {
		for _, line := range lines {
			if strings.Contains(line, "/Volumes/") {
				mountPoint := strings.TrimSpace(line)
				device.MountPoint = mountPoint

				// Get capacity
				dfCmd := exec.Command("df", "-k", mountPoint)
				dfOut, dfErr := dfCmd.Output()
				if dfErr == nil {
					dfLines := strings.Split(string(dfOut), "\n")
					if len(dfLines) > 1 {
						fields := strings.Fields(dfLines[1])
						if len(fields) > 1 {
							var sizeKB uint64
							fmt.Sscanf(fields[1], "%d", &sizeKB)
							device.Capacity = sizeKB * 1024
						}
					}
				}
				break
			}
		}
	}
}

// handleNewDevice processes a newly connected USB device
func (m *USBMonitor) handleNewDevice(info *USBDeviceInfo) {
	deviceID := fmt.Sprintf("%s:%s", info.VendorID, info.ProductID)

	// Set default values if empty
	if info.VendorName == "" {
		info.VendorName = "Unknown Vendor"
	}
	if info.ProductName == "" {
		info.ProductName = "Unknown Device"
	}
	if info.VendorID == "" {
		info.VendorID = "0000"
	}
	if info.ProductID == "" {
		info.ProductID = "0000"
	}

	// Check if device is already authorized
	if m.authMgr.IsAuthorized(deviceID, info.SerialNumber) {
		log.Printf("Device %s is already authorized", deviceID)
		m.allowDevice(info)
		return
	}

	// Check auto-approve list
	if m.isAutoApprove(info) {
		log.Printf("Device %s is in auto-approve list", deviceID)
		if err := m.authMgr.AuthorizeDevice(deviceID, info.SerialNumber, info.ProductName); err != nil {
			log.Printf("Failed to authorize device: %v", err)
			return
		}
		m.allowDevice(info)
		return
	}

	// Request authorization
	m.requestAuthorization(info, deviceID)
}

// isAutoApprove checks if device should be automatically approved
func (m *USBMonitor) isAutoApprove(info *USBDeviceInfo) bool {
	deviceID := fmt.Sprintf("%s:%s", info.VendorID, info.ProductID)
	for _, approved := range m.config.AutoApprove {
		if approved == deviceID {
			return true
		}
	}
	return false
}

// requestAuthorization shows password prompt to user
func (m *USBMonitor) requestAuthorization(info *USBDeviceInfo, deviceID string) {
	// Block the device immediately
	m.blockDevice(info)

	// Show authorization dialog
	authorized, err := ShowAuthDialog(info, m.config, m.authMgr)
	if err != nil {
		log.Printf("Authorization dialog error: %v", err)
		return
	}

	if authorized {
		if err := m.authMgr.AuthorizeDevice(deviceID, info.SerialNumber, info.ProductName); err != nil {
			log.Printf("Failed to authorize device: %v", err)
			return
		}
		m.allowDevice(info)
		log.Printf("Device %s authorized by user", deviceID)
	} else {
		log.Printf("Device %s rejected by user", deviceID)
		m.ejectDevice(info)
	}
}

// blockDevice blocks the USB device from being used
func (m *USBMonitor) blockDevice(info *USBDeviceInfo) {
	if info.Capacity > 0 && info.MountPoint != "" {
		// Unmount if already mounted
		cmd := exec.Command("diskutil", "unmount", info.MountPoint)
		if err := cmd.Run(); err != nil {
			log.Printf("Failed to unmount device: %v", err)
		}
	}
	log.Printf("Device blocked: %s", info.ProductName)
}

// allowDevice allows the USB device to be used
func (m *USBMonitor) allowDevice(info *USBDeviceInfo) {
	if info.Capacity > 0 && info.MountPoint != "" {
		// Remount the device
		cmd := exec.Command("diskutil", "mount", info.MountPoint)
		if err := cmd.Run(); err != nil {
			log.Printf("Failed to mount device: %v", err)
		}
	}
	log.Printf("Device allowed: %s", info.ProductName)
}

// ejectDevice ejects the USB device
func (m *USBMonitor) ejectDevice(info *USBDeviceInfo) {
	if info.MountPoint != "" {
		cmd := exec.Command("diskutil", "eject", info.MountPoint)
		if err := cmd.Run(); err != nil {
			log.Printf("Failed to eject device: %v", err)
		} else {
			log.Printf("Device ejected: %s", info.MountPoint)
		}
	}
}
