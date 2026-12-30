package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Decision is the outcome of asking the user about a device.
type Decision int

const (
	DecisionFailed Decision = iota // could not ask; ask again later
	DecisionAllow
	DecisionDeny
)

const promptTimeout = 5 * time.Minute

var errNoUser = errors.New("no user is logged in")

// Text from the device is passed as an argument, never pasted into a script,
// so a device name cannot inject AppleScript.
const (
	dialogScript = `on run argv
	tell current application to activate
	set r to display dialog (item 1 of argv) with title "USB Device Authorization" buttons {"Allow", "Block"} default button "Block" with icon caution giving up after 300
	if gave up of r then return "block"
	return button returned of r
end run`

	// macOS shows its own password window here. The password never reaches
	// this program, and macOS handles wrong ones. "0" proves it was accepted.
	passwordScript = `on run argv
	try
		return do shell script "/usr/bin/id -u" with prompt (item 1 of argv) with administrator privileges
	on error number -128
		return "cancelled"
	end try
end run`

	notifyScript = `on run argv
	display notification (item 2 of argv) with title (item 1 of argv)
end run`
)

// Prompter talks to the person logged in at the screen.
type Prompter struct{ r Runner }

// Ask shows the device details, then has macOS check an administrator password.
func (p Prompter) Ask(ctx context.Context, message, name string) (Decision, error) {
	ctx, cancel := context.WithTimeout(ctx, promptTimeout+time.Minute)
	defer cancel()

	answer, err := p.osascript(ctx, dialogScript, message)
	if err != nil {
		return DecisionFailed, err
	}
	if answer != "Allow" {
		return DecisionDeny, nil
	}
	answer, err = p.osascript(ctx, passwordScript, fmt.Sprintf("USBGuard wants to allow the USB drive “%s”.", name))
	if err != nil {
		return DecisionFailed, err
	}
	if answer != "0" {
		return DecisionDeny, nil
	}
	return DecisionAllow, nil
}

// Notify shows a desktop notification.
func (p Prompter) Notify(ctx context.Context, title, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := p.osascript(ctx, notifyScript, title, text)
	return err
}

// osascript runs a script inside the logged-in user's session. A system
// service has no access to the desktop by itself.
func (p Prompter) osascript(ctx context.Context, script string, args ...string) (string, error) {
	out, err := p.r.Run(ctx, binStat, "-f", "%u", "/dev/console")
	if err != nil {
		return "", fmt.Errorf("cannot find the logged-in user: %w", err)
	}
	uid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return "", fmt.Errorf("cannot find the logged-in user: %w", err)
	}
	if uid < 500 { // root or a system account: the login window is showing
		return "", errNoUser
	}
	id := strconv.Itoa(uid)
	cmd := append([]string{"asuser", id, binSudo, "-u", "#" + id, binOsascript, "-e", script}, args...)
	out, err = p.r.Run(ctx, binLaunchctl, cmd...)
	if err != nil {
		return "", fmt.Errorf("osascript: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func promptMessage(d *USBDevice) string {
	var b strings.Builder
	b.WriteString("A USB drive that you have not approved was connected. It stays blocked unless you allow it.\n\n")
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\n", label, value)
		}
	}
	line("Name", d.Name())
	line("Serial number", d.SerialNumber)
	line("Vendor and product ID", d.Model())
	line("Port location", fmt.Sprintf("0x%08x", d.LocationID))
	line("Speed", d.Speed)
	for _, k := range d.Disks {
		if k.Physical {
			line("Capacity", fmt.Sprintf("%.1f GB (%s)", float64(k.Size)/1e9, k.Name))
		}
	}
	if d.SerialNumber == "" {
		b.WriteString("\nThis drive has no serial number, so you will be asked again next time.")
	}
	b.WriteString("\nOnly allow drives you trust. Allowing needs an administrator password.")
	return b.String()
}
