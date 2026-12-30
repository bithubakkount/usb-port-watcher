package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMac simulates the macOS commands the service uses.
type fakeMac struct {
	mu       sync.Mutex
	devices  map[uint64]string // registry ID -> plist node
	mounted  map[string]string // disk -> path
	busy     map[string]bool   // disks that only a forced unmount releases
	uid      string
	dialog   string // button pressed; "wait" leaves the dialog open
	password string
	ioregErr error
	calls    []string
	dialogs  []string
	open     int
	maxOpen  int
}

func newMac() *fakeMac {
	return &fakeMac{devices: map[uint64]string{}, mounted: map[string]string{}, busy: map[string]bool{},
		uid: "501", dialog: "Block", password: "0"}
}

func (f *fakeMac) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch name {
	case binIOReg:
		if f.ioregErr != nil {
			return nil, f.ioregErr
		}
		if len(f.devices) == 0 {
			return nil, nil
		}
		return []byte(plist(f.devices)), nil
	case binMount:
		out := "/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)\n"
		for d, p := range f.mounted {
			out += fmt.Sprintf("/dev/%ss1 on %s (msdos, local, nodev)\n", d, p)
		}
		return []byte(out), nil
	case binStat:
		return []byte(f.uid + "\n"), nil
	case binDiskutil:
		f.calls = append(f.calls, strings.Join(args, " "))
		disk := args[len(args)-1]
		switch args[0] {
		case "unmountDisk":
			if f.busy[disk] && args[1] != "force" {
				return nil, errors.New("busy")
			}
			delete(f.mounted, disk)
		case "mountDisk":
			f.mounted[disk] = "/Volumes/" + disk
		}
		return nil, nil
	case binLaunchctl:
		script, scriptArgs := args[7], args[8:]
		switch script {
		case dialogScript:
			f.dialogs = append(f.dialogs, scriptArgs[0])
			f.open++
			f.maxOpen = max(f.maxOpen, f.open)
			defer func() { f.open-- }()
			for f.dialog == "wait" {
				f.mu.Unlock()
				time.Sleep(time.Millisecond)
				f.mu.Lock()
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			return []byte(f.dialog + "\n"), nil
		case passwordScript:
			return []byte(f.password + "\n"), nil
		case notifyScript:
			f.calls = append(f.calls, "notify "+strings.Join(scriptArgs, "|"))
			return nil, nil
		}
	}
	return nil, fmt.Errorf("unexpected command %s %v", name, args)
}

func (f *fakeMac) did(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, call) {
			return true
		}
	}
	return false
}

func plist(nodes map[uint64]string) string {
	s := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><array>`
	for _, n := range nodes {
		s += n
	}
	return s + "</array></plist>"
}

func usbNode(id uint64, name, serial, children string) string {
	if serial != "" {
		serial = "<key>USB Serial Number</key><string>" + serial + "</string>"
	}
	return fmt.Sprintf(`<dict><key>IORegistryEntryID</key><integer>%d</integer>
<key>idVendor</key><integer>1921</integer><key>idProduct</key><integer>21863</integer>
<key>USB Vendor Name</key><string>SanDisk</string><key>USB Product Name</key><string>%s</string>%s
<key>locationID</key><integer>%d</integer><key>Device Speed</key><integer>2</integer>
<key>bDeviceClass</key><integer>0</integer><key>Removable</key><true/><key>x</key><data>AAA=</data>
<key>IORegistryEntryChildren</key><array>%s</array></dict>`, id, name, serial, id<<20, children)
}

// driveNode nests the disk the way macOS does: interface, driver, then media.
func driveNode(id uint64, serial, disk string) string {
	return usbNode(id, "Cruzer Blade", serial, `<dict><key>bInterfaceNumber</key><integer>0</integer>
<key>idVendor</key><integer>1921</integer><key>idProduct</key><integer>21863</integer><key>bInterfaceClass</key><integer>8</integer>
<key>IORegistryEntryChildren</key><array><dict><key>IOClass</key><string>IOUSBMassStorageDriver</string>
<key>idVendor</key><integer>1921</integer><key>idProduct</key><integer>21863</integer>
<key>IORegistryEntryChildren</key><array><dict><key>BSD Name</key><string>`+disk+`</string><key>Size</key><integer>31000000000</integer>
<key>IORegistryEntryChildren</key><array><dict><key>BSD Name</key><string>`+disk+`s1</string></dict></array>
</dict></array></dict></array></dict>`)
}

func keyboardNode(id uint64) string {
	return usbNode(id, "Keyboard", "", `<dict><key>bInterfaceNumber</key><integer>0</integer><key>bInterfaceClass</key><integer>3</integer></dict>`)
}

func newTestMonitor(t *testing.T, f *fakeMac, change func(*Config)) *USBMonitor {
	t.Helper()
	c := defaultConfig()
	c.AuthDBPath = filepath.Join(t.TempDir(), "auth.db")
	if change != nil {
		change(c)
	}
	auth, err := NewAuthManager(c.AuthDBPath)
	if err != nil {
		t.Fatal(err)
	}
	m := NewUSBMonitor(auth, c, f)
	t.Cleanup(func() { m.cancel(); m.wg.Wait() })
	m.scan() // nothing connected yet
	return m
}

// answer waits for the open prompt to finish and applies the result.
func answer(t *testing.T, m *USBMonitor) {
	t.Helper()
	select {
	case r := <-m.results:
		m.finishPrompt(r)
	case <-time.After(5 * time.Second):
		t.Fatal("no prompt was answered")
	}
}

func check(t *testing.T, ok bool, what string) {
	t.Helper()
	if !ok {
		t.Error("failed: " + what)
	}
}

func TestParseDevice(t *testing.T) {
	d, err := parseIOReg([]byte(plist(map[uint64]string{7: driveNode(7, "4C53", "disk4")})))
	if err != nil || len(d) != 1 {
		t.Fatalf("got %d devices, %v", len(d), err)
	}
	check(t, d[0].Name() == "SanDisk Cruzer Blade", "name is clean")
	check(t, d[0].SerialNumber == "4C53", "serial is clean")
	check(t, d[0].Model() == "0781:5567", "ID is hex")
	check(t, d[0].Speed == "480 Mb/s", "speed")
	check(t, len(d[0].Disks) == 1 && d[0].Disks[0].Name == "disk4" && d[0].Disks[0].Physical, "one whole disk")
}

func TestParseHubGivesEachDiskToItsDevice(t *testing.T) {
	child := driveNode(9, "S", "disk6")
	hub := usbNode(8, "Hub", "", child)
	// ioreg can list a device both under its hub and as its own tree.
	d, err := parseIOReg([]byte(plist(map[uint64]string{8: hub, 9: child})))
	if err != nil || len(d) != 2 {
		t.Fatalf("got %d devices, %v", len(d), err)
	}
	for _, x := range d {
		check(t, (x.RegistryID == 9) == (len(x.Disks) == 1), "disk belongs to the drive, not the hub")
	}
}

func TestParseAPFSContainer(t *testing.T) {
	node := strings.Replace(driveNode(7, "S", "disk4"), "<key>BSD Name</key><string>disk4s1</string>",
		`<key>BSD Name</key><string>disk4s1</string><key>IORegistryEntryChildren</key><array><dict><key>BSD Name</key><string>disk5</string></dict></array>`, 1)
	d, _ := parseIOReg([]byte(plist(map[uint64]string{7: node})))
	check(t, len(d) == 1 && len(d[0].Disks) == 2 && !d[0].Disks[1].Physical, "container found below its disk")
}

func TestHostileNames(t *testing.T) {
	for _, name := range []string{"a\x01b", "a&#1;b", "a\xffb", "a\nPassword: \u202eb", ""} {
		d, err := parseIOReg([]byte(plist(map[uint64]string{7: usbNode(7, name, "", "")})))
		if err != nil || len(d) != 1 {
			t.Fatalf("name %q hid the device: %v", name, err)
		}
		check(t, !strings.ContainsAny(d[0].Name(), "\n\x01\u202e"), "name is safe to show")
	}
	if _, err := parseIOReg([]byte("<plist><array><dict>")); err == nil {
		t.Error("cut-off output must be an error")
	}
}

func TestParseMounts(t *testing.T) {
	m := parseMounts("/dev/disk3s1s1 on / (apfs, sealed)\ndevfs on /dev (devfs)\n/dev/disk4s1 on /Volumes/My on (x) disk (msdos, local)\nmsdos://disk5s1/A on /Volumes/A (msdos)\n")
	want := []Mount{{"disk3", "/"}, {"disk4", "/Volumes/My on (x) disk"}, {"disk5", "/Volumes/A"}}
	check(t, fmt.Sprint(m) == fmt.Sprint(want), fmt.Sprint(m))
}

func TestRefuse(t *testing.T) {
	f := newMac()
	m := newTestMonitor(t, f, nil)
	f.devices[7], f.mounted["disk4"], f.busy["disk4"] = driveNode(7, "S", "disk4"), "/Volumes/A", true
	f.mounted["disk9"] = "/Volumes/Backup" // some other drive
	m.scan()
	check(t, f.did("unmountDisk force disk4"), "busy drive is forced")
	answer(t, m)
	check(t, f.did("eject disk4"), "refused drive is ejected")
	check(t, !f.did("unmountDisk disk9") && !f.did("eject disk9"), "other drive is untouched")

	f.mu.Lock()
	f.mounted["disk4"] = "/Volumes/A" // mounted again by hand
	f.mu.Unlock()
	m.scan()
	_, still := f.mounted["disk4"]
	check(t, !still, "refused drive is unmounted again")
	check(t, len(f.dialogs) == 1, "not asked twice")
}

func TestAllowIsRemembered(t *testing.T) {
	f := newMac()
	f.dialog = "Allow"
	m := newTestMonitor(t, f, nil)
	f.devices[7], f.mounted["disk4"] = driveNode(7, "S", "disk4"), "/Volumes/A"
	m.scan()
	answer(t, m)
	check(t, f.mounted["disk4"] != "", "approved drive is mounted")
	delete(f.devices, 7)
	m.scan()
	f.devices[8] = driveNode(8, "S", "disk4")
	m.scan()
	check(t, len(f.dialogs) == 1 && f.mounted["disk4"] != "", "known drive is not asked about")
	f.devices[9], f.mounted["disk5"] = driveNode(9, "OTHER", "disk5"), "/Volumes/B"
	f.dialog = "Block"
	m.scan()
	answer(t, m)
	check(t, len(f.dialogs) == 2 && f.mounted["disk5"] == "", "same model, other serial is blocked")

	again, err := NewAuthManager(m.config.AuthDBPath)
	check(t, err == nil && len(again.authorized) == 1, "approval survives a restart")
}

func TestNoSerialAskedEveryTime(t *testing.T) {
	f := newMac()
	f.dialog = "Allow"
	m := newTestMonitor(t, f, nil)
	for id := uint64(7); id < 9; id++ {
		f.devices = map[uint64]string{id: driveNode(id, "", "disk4")}
		m.scan()
		answer(t, m)
	}
	check(t, len(f.dialogs) == 2, "asked at each connection")
}

func TestPasswordCancelledMeansBlocked(t *testing.T) {
	f := newMac()
	f.dialog, f.password = "Allow", "cancelled"
	m := newTestMonitor(t, f, nil)
	f.devices[7] = driveNode(7, "S", "disk4")
	m.scan()
	answer(t, m)
	check(t, f.did("eject disk4") && !f.did("mountDisk"), "no password, no access")
}

func TestNobodyLoggedIn(t *testing.T) {
	f := newMac()
	f.uid = "0"
	m := newTestMonitor(t, f, nil)
	f.devices[7], f.mounted["disk4"] = driveNode(7, "S", "disk4"), "/Volumes/A"
	m.scan()
	answer(t, m)
	check(t, f.mounted["disk4"] == "" && !f.did("eject"), "blocked but not refused")
	f.uid, f.dialog = "501", "Allow"
	m.devices[7].askAfter = time.Time{}
	m.scan()
	answer(t, m)
	check(t, f.mounted["disk4"] != "", "asked after login")
}

func TestUnplugClosesDialog(t *testing.T) {
	f := newMac()
	f.dialog = "wait"
	m := newTestMonitor(t, f, nil)
	f.devices[7], f.devices[8] = driveNode(7, "A", "disk4"), driveNode(8, "B", "disk5")
	m.scan()
	m.scan()
	first := m.prompting
	f.mu.Lock()
	delete(f.devices, first)
	f.mu.Unlock()
	m.scan()
	answer(t, m)
	m.scan()
	check(t, m.cancelPrompt != nil && m.prompting != first, "next drive is asked about")
	f.mu.Lock()
	f.dialog = "Block"
	f.mu.Unlock()
	answer(t, m)
	check(t, f.maxOpen == 1, "one dialog at a time")
}

func TestScanFailureKeepsState(t *testing.T) {
	f := newMac()
	m := newTestMonitor(t, f, nil)
	f.devices[7] = driveNode(7, "S", "disk4")
	m.scan()
	answer(t, m)
	f.ioregErr = errors.New("boom")
	m.scan()
	f.ioregErr = nil
	m.scan()
	check(t, len(f.dialogs) == 1 && m.devices[7].state == stateDenied, "refusal is kept")
}

func TestStartupDriveIsNotForced(t *testing.T) {
	f := newMac()
	f.dialog = "wait"
	f.devices[7], f.mounted["disk4"], f.busy["disk4"] = driveNode(7, "S", "disk4"), "/Volumes/A", true
	newTestMonitor(t, f, nil)
	check(t, f.did("unmountDisk disk4") && !f.did("unmountDisk force"), "drive in use at startup is not forced")
}

func TestSystemDriveIsNeverBlocked(t *testing.T) {
	f := newMac()
	f.devices[7] = driveNode(7, "S", "disk3") // the fake Mac runs from disk3
	newTestMonitor(t, f, nil)
	check(t, len(f.calls) == 0 && len(f.dialogs) == 0, "system drive is left alone")
}

func TestKeyboardIsReportedOnce(t *testing.T) {
	f := newMac()
	m := newTestMonitor(t, f, nil)
	f.devices[7], f.mounted["disk4"] = keyboardNode(7), "/Volumes/Backup"
	m.scan()
	m.scan()
	m.wg.Wait()
	check(t, len(f.calls) == 1 && f.did("notify USB device connected (not blocked)"), fmt.Sprint(f.calls))
}

func TestSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*Config)
		notices int
	}{
		"auto_approve":                {func(c *Config) { c.AutoApprove = []string{"0781:5567"} }, 0},
		"block_unknown_devices false": {func(c *Config) { c.BlockUnknownDevices = false }, 1},
		"notifications false": {func(c *Config) {
			c.BlockUnknownDevices, c.ShowDesktopNotifications = false, false
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMac()
			m := newTestMonitor(t, f, tc.change)
			f.devices[7], f.mounted["disk4"] = driveNode(7, "S", "disk4"), "/Volumes/A"
			m.scan()
			m.wg.Wait()
			check(t, f.mounted["disk4"] != "" && len(f.dialogs) == 0 && len(f.calls) == tc.notices, fmt.Sprint(f.calls))
		})
	}
}

func TestLoadConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	load := func(s string) *Config {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		return LoadConfig(path)
	}
	c := load("scan_interval: -1\nauto_approve: [\"0x781:5567\", \"1921:21863\", 0781:ABCD]\n")
	check(t, c.ScanInterval == 2, "bad interval is replaced")
	check(t, fmt.Sprint(c.AutoApprove) == "[0781:5567 0781:abcd]", fmt.Sprint(c.AutoApprove))
	check(t, c.BlockUnknownDevices, "missing settings keep the safe default")
	check(t, load(": : [").BlockUnknownDevices, "broken file still blocks")
	check(t, !load("block_unknown_devices: false").BlockUnknownDevices, "false is respected")
	shipped := LoadConfig("config.yaml")
	check(t, fmt.Sprintf("%+v", shipped) == fmt.Sprintf("%+v", defaultConfig()), "shipped config matches the defaults")
}

func TestOldApprovalsAreSetAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.db")
	if err := os.WriteFile(path, []byte(`[{"device_id":"1921:21863"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	am, err := NewAuthManager(path)
	_, statErr := os.Stat(path + ".old")
	check(t, err == nil && len(am.authorized) == 0 && statErr == nil, "old file kept aside")
}

func TestConcurrentApprovals(t *testing.T) {
	am, _ := NewAuthManager(filepath.Join(t.TempDir(), "auth.db"))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := &USBDevice{SerialNumber: fmt.Sprint(i)}
			_ = am.Authorize(d)
			check(t, am.IsAuthorized(d), "approved")
		}()
	}
	wg.Wait()
}

func TestRunningLoop(t *testing.T) {
	f := newMac()
	f.dialog = "Allow"
	f.devices[7], f.mounted["disk4"] = driveNode(7, "S", "disk4"), "/Volumes/A"
	c := defaultConfig()
	c.AuthDBPath = filepath.Join(t.TempDir(), "auth.db")
	auth, _ := NewAuthManager(c.AuthDBPath)
	m := NewUSBMonitor(auth, c, f)
	m.Start()
	for i := 0; i < 500 && !f.did("mountDisk disk4"); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	m.Stop()
	check(t, f.did("unmountDisk disk4") && f.did("mountDisk disk4"), "blocked, asked, then mounted")
}
