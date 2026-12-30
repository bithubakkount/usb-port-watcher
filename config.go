package main

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config holds the application configuration
type Config struct {
	// USB monitoring settings
	ScanInterval int      `yaml:"scan_interval"`
	AutoApprove  []string `yaml:"auto_approve"`

	// Database settings
	AuthDBPath string `yaml:"auth_db_path"`

	// Security settings
	BlockUnknownDevices bool `yaml:"block_unknown_devices"`
	LogAllAccess        bool `yaml:"log_all_access"`

	// Notification settings
	ShowDesktopNotifications bool `yaml:"show_desktop_notifications"`
}

// LoadConfig loads configuration from YAML file
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Create default config
			return createDefaultConfig(path)
		}
		return nil, fmt.Errorf("failed to read config: %v", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config: %v", err)
	}

	// Set defaults for missing values
	if config.ScanInterval == 0 {
		config.ScanInterval = 2
	}
	if config.AuthDBPath == "" {
		config.AuthDBPath = "/var/db/usbguard/auth.db"
	}

	return &config, nil
}

// createDefaultConfig creates a default configuration file
func createDefaultConfig(path string) (*Config, error) {
	config := &Config{
		ScanInterval:             2,
		AutoApprove:              []string{},
		AuthDBPath:               "/var/db/usbguard/auth.db",
		BlockUnknownDevices:      true,
		LogAllAccess:             true,
		ShowDesktopNotifications: true,
	}

	// Create directory for config if needed
	dir := getConfigDir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %v", err)
	}

	// Write default config
	data, err := yaml.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal config: %v", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return nil, fmt.Errorf("failed to write config: %v", err)
	}

	return config, nil
}

// getConfigDir extracts directory from config path
func getConfigDir(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[:i]
		}
	}
	return "."
}
