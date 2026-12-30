package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const authDBVersion = 2

// AuthManager stores the devices the user has approved.
type AuthManager struct {
	dbPath     string
	mu         sync.RWMutex
	authorized map[string]AuthorizedDevice
}

// AuthorizedDevice is one approved device.
type AuthorizedDevice struct {
	Model        string    `json:"model"` // vendor:product in hex
	SerialNumber string    `json:"serial_number"`
	Name         string    `json:"name"`
	AuthorizedAt time.Time `json:"authorized_at"`
}

type authDB struct {
	Version int                `json:"version"`
	Devices []AuthorizedDevice `json:"devices"`
}

// NewAuthManager opens the approval list, creating its folder if needed.
func NewAuthManager(dbPath string) (*AuthManager, error) {
	am := &AuthManager{dbPath: dbPath, authorized: map[string]AuthorizedDevice{}}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		return nil, fmt.Errorf("failed to create auth directory: %w", err)
	}
	data, err := os.ReadFile(dbPath)
	if errors.Is(err, os.ErrNotExist) {
		return am, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read approved devices: %w", err)
	}

	var db authDB
	if err := json.Unmarshal(data, &db); err != nil || db.Version != authDBVersion {
		// Damaged, or written by the first version, whose IDs were garbled.
		// Start empty: devices get blocked and asked about again.
		old := dbPath + ".old"
		if err := os.Rename(dbPath, old); err != nil {
			return nil, fmt.Errorf("failed to set aside unreadable approvals: %w", err)
		}
		log.Printf("Approved devices could not be read; moved to %s and starting empty", old)
		return am, nil
	}
	for _, d := range db.Devices {
		am.authorized[authKey(d.Model, d.SerialNumber)] = d
	}
	return am, nil
}

func authKey(model, serial string) string { return model + ":" + serial }

// IsAuthorized reports whether the device was approved. A device without a
// serial number never is, because every unit of that model would match.
func (am *AuthManager) IsAuthorized(d *USBDevice) bool {
	if d.SerialNumber == "" {
		return false
	}
	am.mu.RLock()
	defer am.mu.RUnlock()
	_, ok := am.authorized[authKey(d.Model(), d.SerialNumber)]
	return ok
}

// Authorize remembers a device. Without a serial number there is nothing to
// remember it by, so it does nothing.
func (am *AuthManager) Authorize(d *USBDevice) error {
	if d.SerialNumber == "" {
		return nil
	}
	am.mu.Lock()
	defer am.mu.Unlock()
	am.authorized[authKey(d.Model(), d.SerialNumber)] = AuthorizedDevice{
		Model: d.Model(), SerialNumber: d.SerialNumber, Name: d.Name(), AuthorizedAt: time.Now(),
	}
	return am.save()
}

// save replaces the file in one step, so a crash cannot leave half a file.
func (am *AuthManager) save() error {
	db := authDB{Version: authDBVersion, Devices: []AuthorizedDevice{}}
	for _, d := range am.authorized {
		db.Devices = append(db.Devices, d)
	}
	data, err := json.MarshalIndent(db, "", "  ")
	if err != nil {
		return err
	}
	tmp := am.dbPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, am.dbPath)
}
