package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// AuthManager handles device authorization
type AuthManager struct {
	dbPath     string
	authorized map[string]AuthorizedDevice
}

// AuthorizedDevice represents an authorized USB device
type AuthorizedDevice struct {
	DeviceID     string    `json:"device_id"`
	SerialNumber string    `json:"serial_number"`
	ProductName  string    `json:"product_name"`
	AuthorizedAt time.Time `json:"authorized_at"`
}

// NewAuthManager creates a new auth manager
func NewAuthManager(dbPath string) (*AuthManager, error) {
	am := &AuthManager{
		dbPath:     dbPath,
		authorized: make(map[string]AuthorizedDevice),
	}

	// Create directory if it doesn't exist
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create auth directory: %v", err)
	}

	// Load existing authorized devices
	if err := am.load(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to load authorized devices: %v", err)
	}

	return am, nil
}

// IsAuthorized checks if a device is authorized
func (am *AuthManager) IsAuthorized(deviceID, serialNumber string) bool {
	key := am.getDeviceKey(deviceID, serialNumber)
	_, exists := am.authorized[key]
	return exists
}

// AuthorizeDevice authorizes a device
func (am *AuthManager) AuthorizeDevice(deviceID, serialNumber, productName string) error {
	key := am.getDeviceKey(deviceID, serialNumber)
	am.authorized[key] = AuthorizedDevice{
		DeviceID:     deviceID,
		SerialNumber: serialNumber,
		ProductName:  productName,
		AuthorizedAt: time.Now(),
	}
	return am.save()
}

// RemoveAuthorization removes device authorization
func (am *AuthManager) RemoveAuthorization(deviceID, serialNumber string) error {
	key := am.getDeviceKey(deviceID, serialNumber)
	delete(am.authorized, key)
	return am.save()
}

// getDeviceKey returns a unique key for a device
func (am *AuthManager) getDeviceKey(deviceID, serialNumber string) string {
	if serialNumber != "" {
		return fmt.Sprintf("%s-%s", deviceID, serialNumber)
	}
	return deviceID
}

// load loads authorized devices from disk
func (am *AuthManager) load() error {
	data, err := os.ReadFile(am.dbPath)
	if err != nil {
		return err
	}

	var devices []AuthorizedDevice
	if err := json.Unmarshal(data, &devices); err != nil {
		return err
	}

	for _, dev := range devices {
		key := am.getDeviceKey(dev.DeviceID, dev.SerialNumber)
		am.authorized[key] = dev
	}

	return nil
}

// save saves authorized devices to disk
func (am *AuthManager) save() error {
	devices := make([]AuthorizedDevice, 0, len(am.authorized))
	for _, dev := range am.authorized {
		devices = append(devices, dev)
	}

	data, err := json.MarshalIndent(devices, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(am.dbPath, data, 0600)
}

// GetCurrentUsername gets the currently logged-in user
func GetCurrentUsername() (string, error) {
	cmd := exec.Command("stat", "-f", "%Su", "/dev/console")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// ShowAuthDialog displays a password prompt to the user using system authentication
func ShowAuthDialog(info *USBDeviceInfo, config *Config, authMgr *AuthManager) (bool, error) {
	// Get current user
	username, err := GetCurrentUsername()
	if err != nil {
		log.Printf("Failed to get current user: %v", err)
		username = "Unknown"
	}

	// Build the dialog message
	message := buildAuthMessage(info, username)

	// Create AppleScript for dialog with secure password entry
	script := fmt.Sprintf(`
set userPassword to ""
try
	display dialog "%s" with title "USB Device Authorization" default answer "" buttons {"Cancel", "Authorize"} default button "Authorize" with hidden answer
	set userPassword to text returned of result
on error errStr
	return "cancelled"
end try

-- Verify password using native macOS authentication
do shell script "dscl localhost -authonly %s " & quoted form of userPassword with administrator privileges
if result is not "" then
	display dialog "Invalid password. Device access denied." with title "Authorization Failed" buttons {"OK"} default button "OK"
	return "failed"
end if
return "success"
	`, escapeAppleScript(message), username)

	cmd := exec.Command("osascript", "-e", script)
	output, err := cmd.CombinedOutput()

	if err != nil {
		log.Printf("Authentication dialog error: %v", err)
		return false, nil
	}

	result := strings.TrimSpace(string(output))
	return result == "success", nil
}

// buildAuthMessage creates a detailed message about the USB device
func buildAuthMessage(info *USBDeviceInfo, username string) string {
	var msg strings.Builder

	msg.WriteString(fmt.Sprintf("User: %s\n", username))
	msg.WriteString("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n\n")
	msg.WriteString("A USB device has been detected. Please authorize to allow access.\n\n")
	msg.WriteString("📱 DEVICE INFORMATION:\n")
	msg.WriteString("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n")
	msg.WriteString(fmt.Sprintf("Device:      %s %s\n", info.VendorName, info.ProductName))

	if info.Manufacturer != "" && info.Manufacturer != info.VendorName {
		msg.WriteString(fmt.Sprintf("Manufacturer: %s\n", info.Manufacturer))
	}

	if info.SerialNumber != "" {
		msg.WriteString(fmt.Sprintf("Serial #:    %s\n", info.SerialNumber))
	}

	if info.Port > 0 {
		msg.WriteString(fmt.Sprintf("Port:        %d\n", info.Port))
	}

	if info.LocationID != "" {
		msg.WriteString(fmt.Sprintf("Location ID: %s\n", info.LocationID))
	}

	if info.VendorID != "" {
		msg.WriteString(fmt.Sprintf("Vendor ID:   %s\n", info.VendorID))
	}

	if info.ProductID != "" {
		msg.WriteString(fmt.Sprintf("Product ID:  %s\n", info.ProductID))
	}

	if info.IsHub {
		msg.WriteString("Type:         🔌 USB Hub (Port Expander)\n")
	} else if info.Capacity > 0 {
		msg.WriteString("Type:         💾 Mass Storage Device\n")
		capacityGB := float64(info.Capacity) / (1024 * 1024 * 1024)
		msg.WriteString(fmt.Sprintf("Capacity:     %.2f GB\n", capacityGB))
		if info.MountPoint != "" {
			msg.WriteString(fmt.Sprintf("Mount Point: %s\n", info.MountPoint))
		}
	} else {
		msg.WriteString("Type:         🔌 Other USB Device\n")
	}

	if info.Speed != "" {
		msg.WriteString(fmt.Sprintf("Speed:       %s\n", info.Speed))
	}

	msg.WriteString("\n")
	msg.WriteString("⚠️  SECURITY NOTICE:\n")
	msg.WriteString("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n")
	msg.WriteString("• Authorizing allows FULL access to this device\n")
	msg.WriteString("• Data can be read from or written to this device\n")
	msg.WriteString("• Malicious devices can simulate keyboard input\n")
	msg.WriteString("• Only authorize devices you trust completely\n\n")
	msg.WriteString("Enter your system password to authorize this device:\n\n")
	msg.WriteString("Password: ")

	return msg.String()
}

// escapeAppleScript escapes special characters for AppleScript
func escapeAppleScript(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"\n", `\n`,
		"\r", `\r`,
		"\t", `\t`,
	)
	return replacer.Replace(s)
}
