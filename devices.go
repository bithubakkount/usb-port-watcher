package main

import (
	"sync"
	"time"
)

// DeviceRegistry tracks all connected devices and their state
type DeviceRegistry struct {
	mu      sync.RWMutex
	devices map[string]*TrackedDevice
}

// TrackedDevice represents a tracked USB device
type TrackedDevice struct {
	Info         *USBDeviceInfo
	State        DeviceState
	FirstSeen    time.Time
	LastSeen     time.Time
	AuthAttempts int
}

// DeviceState represents the state of a device
type DeviceState int

const (
	StateUnknown DeviceState = iota
	StateBlocked
	StatePendingAuth
	StateAuthorized
	StateEjected
)

// NewDeviceRegistry creates a new device registry
func NewDeviceRegistry() *DeviceRegistry {
	return &DeviceRegistry{
		devices: make(map[string]*TrackedDevice),
	}
}

// AddOrUpdate adds or updates a device in the registry
func (dr *DeviceRegistry) AddOrUpdate(deviceID string, info *USBDeviceInfo) *TrackedDevice {
	dr.mu.Lock()
	defer dr.mu.Unlock()

	now := time.Now()

	if dev, exists := dr.devices[deviceID]; exists {
		dev.LastSeen = now
		dev.Info = info
		return dev
	}

	dev := &TrackedDevice{
		Info:      info,
		State:     StateUnknown,
		FirstSeen: now,
		LastSeen:  now,
	}
	dr.devices[deviceID] = dev
	return dev
}

// Get returns a device from the registry
func (dr *DeviceRegistry) Get(deviceID string) (*TrackedDevice, bool) {
	dr.mu.RLock()
	defer dr.mu.RUnlock()

	dev, exists := dr.devices[deviceID]
	return dev, exists
}

// UpdateState updates the state of a device
func (dr *DeviceRegistry) UpdateState(deviceID string, state DeviceState) {
	dr.mu.Lock()
	defer dr.mu.Unlock()

	if dev, exists := dr.devices[deviceID]; exists {
		dev.State = state
	}
}

// Remove removes a device from the registry
func (dr *DeviceRegistry) Remove(deviceID string) {
	dr.mu.Lock()
	defer dr.mu.Unlock()

	delete(dr.devices, deviceID)
}

// GetAll returns all tracked devices
func (dr *DeviceRegistry) GetAll() map[string]*TrackedDevice {
	dr.mu.RLock()
	defer dr.mu.RUnlock()

	result := make(map[string]*TrackedDevice)
	for k, v := range dr.devices {
		result[k] = v
	}
	return result
}

// GetDevicesByState returns devices with a specific state
func (dr *DeviceRegistry) GetDevicesByState(state DeviceState) []*TrackedDevice {
	dr.mu.RLock()
	defer dr.mu.RUnlock()

	var result []*TrackedDevice
	for _, dev := range dr.devices {
		if dev.State == state {
			result = append(result, dev)
		}
	}
	return result
}
