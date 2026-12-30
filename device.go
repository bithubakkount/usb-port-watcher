package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const usbClassHub = 9

// USBDevice is one connected USB device and the disks that belong to it.
type USBDevice struct {
	RegistryID   uint64 // unique for each connection, so a re-plug is a new ID
	VendorID     uint16
	ProductID    uint16
	VendorName   string
	ProductName  string
	SerialNumber string
	LocationID   uint32
	Speed        string
	IsHub        bool
	Interfaces   []uint8 // USB interface class codes
	Disks        []Disk  // whole disks, including APFS containers
}

// Disk is a whole disk, such as disk4.
type Disk struct {
	Name     string
	Size     uint64
	Physical bool // false for an APFS container that lives on another disk
}

// Model returns the vendor and product ID in the usual hex form, 0781:5567.
func (d *USBDevice) Model() string {
	return fmt.Sprintf("%04x:%04x", d.VendorID, d.ProductID)
}

// Name returns a printable name for the device.
func (d *USBDevice) Name() string {
	name := strings.TrimSpace(d.VendorName + " " + d.ProductName)
	if name == "" {
		return "Unnamed device"
	}
	return name
}

func (d *USBDevice) hasDisk(name string) bool {
	for _, k := range d.Disks {
		if k.Name == name {
			return true
		}
	}
	return false
}

// listUSBDevices asks the I/O Registry for every USB device with everything
// attached below it. That tree says which disk belongs to which device.
func listUSBDevices(ctx context.Context, r Runner) ([]*USBDevice, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := r.Run(ctx, binIOReg, "-a", "-l", "-r", "-c", "IOUSBHostDevice")
	if err != nil {
		return nil, fmt.Errorf("ioreg: %w", err)
	}
	return parseIOReg(out)
}

func parseIOReg(out []byte) ([]*USBDevice, error) {
	root, err := parsePlist(out)
	if err != nil {
		return nil, fmt.Errorf("cannot read ioreg output: %w", err)
	}
	w := &regWalker{seen: map[uint64]bool{}}
	switch v := root.(type) {
	case nil:
	case []any:
		for _, n := range v {
			w.walk(n, nil, false)
		}
	case map[string]any:
		w.walk(v, nil, false)
	default:
		return nil, fmt.Errorf("unexpected ioreg output")
	}
	return w.devices, nil
}

type regWalker struct {
	devices []*USBDevice
	seen    map[uint64]bool
}

var diskName = regexp.MustCompile(`^disk\d+$`)

func (w *regWalker) walk(node any, parent *USBDevice, insideMedia bool) {
	n, ok := node.(map[string]any)
	if !ok {
		return
	}
	dev := parent
	if isDeviceNode(n, parent) {
		dev = newUSBDevice(n)
		if w.seen[dev.RegistryID] {
			return // already listed under its hub, or as its own tree
		}
		w.seen[dev.RegistryID] = true
		w.devices = append(w.devices, dev)
		insideMedia = false
	} else if dev != nil {
		if c, ok := n["bInterfaceClass"].(uint64); ok {
			dev.Interfaces = append(dev.Interfaces, uint8(c))
		}
		if bsd := str(n, "BSD Name"); diskName.MatchString(bsd) && !dev.hasDisk(bsd) {
			dev.Disks = append(dev.Disks, Disk{Name: bsd, Size: num(n, "Size"), Physical: !insideMedia})
			insideMedia = true
		}
	}
	children, _ := n["IORegistryEntryChildren"].([]any)
	for _, c := range children {
		w.walk(c, dev, insideMedia)
	}
}

// isDeviceNode tells a USB device from its interfaces and drivers, which can
// carry the same ID keys. Only devices have a location of their own.
func isDeviceNode(n map[string]any, parent *USBDevice) bool {
	_, vendor := n["idVendor"].(uint64)
	_, product := n["idProduct"].(uint64)
	_, iface := n["bInterfaceNumber"]
	if !vendor || !product || iface {
		return false
	}
	if parent == nil {
		return true
	}
	loc, ok := n["locationID"].(uint64)
	return ok && uint32(loc) != parent.LocationID
}

func newUSBDevice(n map[string]any) *USBDevice {
	d := &USBDevice{
		RegistryID:   num(n, "IORegistryEntryID"),
		VendorID:     uint16(num(n, "idVendor")),
		ProductID:    uint16(num(n, "idProduct")),
		VendorName:   clean(str(n, "USB Vendor Name", "kUSBVendorString")),
		ProductName:  clean(str(n, "USB Product Name", "kUSBProductString", "IORegistryEntryName")),
		SerialNumber: clean(str(n, "USB Serial Number", "kUSBSerialNumberString")),
		LocationID:   uint32(num(n, "locationID")),
		IsHub:        num(n, "bDeviceClass") == usbClassHub,
		Speed:        speedName(n),
	}
	if d.RegistryID == 0 {
		d.RegistryID = uint64(d.LocationID)<<32 | uint64(d.VendorID)<<16 | uint64(d.ProductID)
	}
	return d
}

func speedName(n map[string]any) string {
	names := []string{"1.5 Mb/s", "12 Mb/s", "480 Mb/s", "5 Gb/s", "10 Gb/s", "20 Gb/s"}
	if s, ok := n["Device Speed"].(uint64); ok && s < uint64(len(names)) {
		return names[s]
	}
	// The newer key numbers the speeds differently: 1 is full, 2 is low.
	if s, ok := n["USBSpeed"].(uint64); ok && s >= 1 && s <= 6 {
		return []string{names[1], names[0], names[2], names[3], names[4], names[5]}[s-1]
	}
	return ""
}

func str(n map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := n[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func num(n map[string]any, key string) uint64 {
	v, _ := n[key].(uint64)
	return v
}

// clean makes text from a device safe to show: no line breaks or invisible
// characters that could fake part of a dialog, and a limited length.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 126 { // the longest string USB allows
		s = string(r[:126])
	}
	return s
}
