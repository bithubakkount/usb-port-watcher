package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds the settings from config.yaml.
type Config struct {
	ScanInterval             int      `yaml:"scan_interval"` // seconds
	AutoApprove              []string `yaml:"auto_approve"`  // hex IDs, "0781:5567"
	AuthDBPath               string   `yaml:"auth_db_path"`
	BlockUnknownDevices      bool     `yaml:"block_unknown_devices"`
	LogAllAccess             bool     `yaml:"log_all_access"`
	ShowDesktopNotifications bool     `yaml:"show_desktop_notifications"`
}

func defaultConfig() *Config {
	return &Config{
		ScanInterval:             2,
		AuthDBPath:               "/var/db/usbguard/auth.db",
		BlockUnknownDevices:      true,
		LogAllAccess:             true,
		ShowDesktopNotifications: true,
	}
}

// LoadConfig reads the settings. Missing ones keep their defaults. A missing
// or broken file gives the defaults, which block: a typo must not leave the
// Mac without protection.
func LoadConfig(path string) *Config {
	config := defaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Cannot read %s, using defaults: %v", path, err)
		}
		return config
	}
	if err := yaml.Unmarshal(data, config); err != nil {
		log.Printf("Cannot understand %s, using defaults: %v", path, err)
		return defaultConfig()
	}
	if config.ScanInterval < 1 || config.ScanInterval > 60 {
		log.Printf("scan_interval must be 1 to 60 seconds, using 2 instead of %d", config.ScanInterval)
		config.ScanInterval = 2
	}
	if config.AuthDBPath == "" {
		config.AuthDBPath = defaultConfig().AuthDBPath
	}
	var approved []string
	for _, entry := range config.AutoApprove {
		id, err := normalizeModel(entry)
		if err != nil {
			log.Printf("Ignoring auto_approve entry: %v", err)
			continue
		}
		approved = append(approved, id)
	}
	config.AutoApprove = approved
	return config
}

// normalizeModel turns "0x781:5567" or "0781:5567" into "0781:5567".
func normalizeModel(s string) (string, error) {
	vendor, product, ok := strings.Cut(strings.ToLower(strings.TrimSpace(s)), ":")
	v, err1 := strconv.ParseUint(strings.TrimPrefix(vendor, "0x"), 16, 16)
	p, err2 := strconv.ParseUint(strings.TrimPrefix(product, "0x"), 16, 16)
	if !ok || err1 != nil || err2 != nil {
		return "", fmt.Errorf("%q is not a hex vendor:product ID such as 0781:5567", s)
	}
	return fmt.Sprintf("%04x:%04x", v, p), nil
}

func (c *Config) autoApproves(d *USBDevice) bool {
	for _, id := range c.AutoApprove {
		if id == d.Model() {
			return true
		}
	}
	return false
}
