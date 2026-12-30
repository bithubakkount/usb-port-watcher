package main

import (
	"bufio"
	"context"
	"errors"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type deviceState int

const (
	statePending deviceState = iota // not approved yet
	stateAllowed
	stateDenied
)

type trackedDevice struct {
	dev      *USBDevice
	state    deviceState
	atStart  bool // was already connected when the service started
	scans    int
	reported bool      // non-storage device already reported
	askAfter time.Time // do not prompt before this time
	lastErr  string    // avoids logging the same failure at every scan
}

type promptResult struct {
	id       uint64
	decision Decision
	err      error
}

// USBMonitor watches USB devices and keeps unapproved drives unmounted.
// Everything below cancel belongs to the loop goroutine alone.
type USBMonitor struct {
	auth    *AuthManager
	config  *Config
	r       Runner
	prompt  Prompter
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	wake    chan struct{}
	results chan promptResult

	devices      map[uint64]*trackedDevice
	started      bool
	prompting    uint64 // device being asked about; valid when cancelPrompt is set
	cancelPrompt context.CancelFunc
	lastScanErr  string
}

// NewUSBMonitor creates a monitor.
func NewUSBMonitor(auth *AuthManager, config *Config, r Runner) *USBMonitor {
	ctx, cancel := context.WithCancel(context.Background())
	return &USBMonitor{
		auth: auth, config: config, r: r, prompt: Prompter{r},
		ctx: ctx, cancel: cancel,
		wake:    make(chan struct{}, 1),
		results: make(chan promptResult, 1),
		devices: map[uint64]*trackedDevice{},
	}
}

// Start begins monitoring in the background.
func (m *USBMonitor) Start() {
	m.wg.Add(2)
	go func() { defer m.wg.Done(); m.loop() }()
	go func() { defer m.wg.Done(); m.watchDiskActivity() }()
}

// Stop ends monitoring and closes any open prompt.
func (m *USBMonitor) Stop() {
	m.cancel()
	m.wg.Wait()
}

func (m *USBMonitor) loop() {
	ticker := time.NewTicker(time.Duration(m.config.ScanInterval) * time.Second)
	defer ticker.Stop()
	for {
		m.scan()
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		case res := <-m.results:
			m.finishPrompt(res)
		}
	}
}

// watchDiskActivity triggers a scan as soon as macOS reports a disk change,
// so a drive is not left mounted until the next timed scan.
func (m *USBMonitor) watchDiskActivity() {
	for m.ctx.Err() == nil {
		cmd := exec.CommandContext(m.ctx, binDiskutil, "activity")
		if out, err := cmd.StdoutPipe(); err == nil && cmd.Start() == nil {
			lines := bufio.NewScanner(out)
			for lines.Scan() {
				if strings.HasPrefix(lines.Text(), "***Disk") {
					select {
					case m.wake <- struct{}{}:
					default:
					}
				}
			}
			_ = cmd.Wait()
		}
		select {
		case <-m.ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
}

func (m *USBMonitor) scan() {
	devices, err := listUSBDevices(m.ctx, m.r)
	var mounts []Mount
	if err == nil {
		mounts, err = listMounts(m.ctx, m.r)
	}
	if err != nil {
		// Keep what we know. Treating this as "nothing connected" would
		// forget refusals and ask about every device again.
		logOnce(&m.lastScanErr, "Scan failed", err)
		return
	}
	m.lastScanErr = ""

	present := map[uint64]bool{}
	for _, d := range devices {
		present[d.RegistryID] = true
		t := m.devices[d.RegistryID]
		if t == nil {
			t = &trackedDevice{atStart: !m.started}
			m.devices[d.RegistryID] = t
			log.Printf("Connected: %q %s serial %q", d.Name(), d.Model(), d.SerialNumber)
		}
		t.dev = d
		t.scans++
		m.handle(t, mountsOf(d, mounts))
	}
	for id, t := range m.devices {
		if present[id] {
			continue
		}
		log.Printf("Disconnected: %q %s", t.dev.Name(), t.dev.Model())
		delete(m.devices, id)
		if m.cancelPrompt != nil && m.prompting == id {
			m.cancelPrompt() // closes the dialog
		}
	}
	m.started = true
}

func (m *USBMonitor) handle(t *trackedDevice, mounts []Mount) {
	if len(t.dev.Disks) == 0 {
		m.reportOther(t)
		return
	}
	if t.state == stateAllowed {
		return
	}
	if t.state == statePending {
		switch {
		case runsMacOS(mounts):
			m.allow(t, "macOS is running from it")
			return
		case m.config.autoApproves(t.dev):
			m.allow(t, "listed in auto_approve")
			return
		case m.auth.IsAuthorized(t.dev):
			m.allow(t, "approved earlier")
			return
		case !m.config.BlockUnknownDevices:
			m.allow(t, "blocking is turned off")
			m.notify("Unknown USB drive connected", t.dev.Name()+" was not blocked because blocking is turned off.")
			return
		}
	}

	// Checked on every scan, so mounting the drive again by hand does not work.
	if len(mounts) > 0 {
		// A drive already in use when the service started may have unsaved
		// data, so it is not forced until the user refuses it.
		force := !t.atStart || t.state == stateDenied
		if err := unmountAll(m.ctx, m.r, mounts, force); err != nil {
			logOnce(&t.lastErr, "NOT BLOCKED, unmount failed for "+t.dev.Name(), err)
		} else {
			t.lastErr = ""
			log.Printf("Blocked: %q unmounted", t.dev.Name())
		}
	}
	if t.state == statePending && m.cancelPrompt == nil && !time.Now().Before(t.askAfter) {
		m.ask(t)
	}
}

// reportOther tells the user about a device that is not a drive. Those cannot
// be blocked from here, and the message says so.
func (m *USBMonitor) reportOther(t *trackedDevice) {
	if t.reported {
		return
	}
	for _, class := range t.dev.Interfaces {
		if class == 8 { // storage whose disk has not appeared, or an empty card reader
			return
		}
	}
	// Interfaces show up shortly after the device does.
	if !t.dev.IsHub && len(t.dev.Interfaces) == 0 && t.scans < 3 {
		return
	}
	t.reported = true
	log.Printf("Not a drive, cannot be blocked: %q %s", t.dev.Name(), t.dev.Model())
	if !t.atStart && !m.config.autoApproves(t.dev) {
		m.notify("USB device connected (not blocked)", t.dev.Name()+". If you did not connect this, unplug it.")
	}
}

func (m *USBMonitor) allow(t *trackedDevice, reason string) {
	t.state = stateAllowed
	if m.config.LogAllAccess {
		log.Printf("Allowed: %q %s serial %q (%s)", t.dev.Name(), t.dev.Model(), t.dev.SerialNumber, reason)
	}
}

// ask prompts for one device at a time, without holding up the scans.
func (m *USBMonitor) ask(t *trackedDevice) {
	ctx, cancel := context.WithCancel(m.ctx)
	m.prompting, m.cancelPrompt = t.dev.RegistryID, cancel
	id, message, name := t.dev.RegistryID, promptMessage(t.dev), t.dev.Name()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		decision, err := m.prompt.Ask(ctx, message, name)
		m.results <- promptResult{id, decision, err} // buffered, one prompt at a time
	}()
}

func (m *USBMonitor) finishPrompt(res promptResult) {
	m.cancelPrompt()
	m.cancelPrompt = nil
	t := m.devices[res.id]
	if t == nil {
		return // unplugged while the dialog was open
	}
	switch res.decision {
	case DecisionAllow:
		if err := m.auth.Authorize(t.dev); err != nil {
			log.Printf("Approval could not be saved, it lasts until unplugged: %v", err)
		}
		m.allow(t, "approved by user")
		for _, d := range t.dev.Disks {
			if err := diskutil(m.ctx, m.r, "mountDisk", d.Name); err != nil {
				log.Printf("Mount failed: %v", err)
			}
		}
	case DecisionDeny:
		t.state = stateDenied
		log.Printf("Refused: %q %s", t.dev.Name(), t.dev.Model())
		for _, d := range t.dev.Disks {
			if !d.Physical {
				continue
			}
			if err := diskutil(m.ctx, m.r, "eject", d.Name); err != nil {
				log.Printf("Eject failed, the drive stays unmounted: %v", err)
			}
		}
	default:
		wait := 30 * time.Second
		if errors.Is(res.err, errNoUser) {
			wait = 5 * time.Second
		}
		t.askAfter = time.Now().Add(wait)
		logOnce(&t.lastErr, "Could not ask about "+t.dev.Name()+", it stays blocked", res.err)
	}
}

func (m *USBMonitor) notify(title, text string) {
	if !m.config.ShowDesktopNotifications {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		if err := m.prompt.Notify(m.ctx, title, text); err != nil && m.ctx.Err() == nil {
			log.Printf("Notification failed: %v", err)
		}
	}()
}

func logOnce(last *string, what string, err error) {
	if msg := err.Error(); msg != *last {
		*last = msg
		log.Printf("%s: %v", what, err)
	}
}
