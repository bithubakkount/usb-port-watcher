package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Mount is one mounted volume.
type Mount struct {
	Disk string // whole disk, such as disk4
	Path string
}

var mountedDisk = regexp.MustCompile(`\b(disk\d+)(?:s\d+)*\b`)

func listMounts(ctx context.Context, r Runner) ([]Mount, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := r.Run(ctx, binMount)
	if err != nil {
		return nil, fmt.Errorf("mount: %w", err)
	}
	return parseMounts(string(out)), nil
}

// parseMounts reads lines such as
// "/dev/disk4s1 on /Volumes/BACKUP (msdos, local, nodev, nosuid)".
func parseMounts(out string) []Mount {
	var mounts []Mount
	for _, line := range strings.Split(out, "\n") {
		source, rest, ok := strings.Cut(line, " on ")
		if !ok {
			continue
		}
		m := mountedDisk.FindStringSubmatch(source)
		if m == nil {
			continue
		}
		if i := strings.LastIndex(rest, " ("); i >= 0 {
			rest = rest[:i]
		}
		mounts = append(mounts, Mount{Disk: m[1], Path: rest})
	}
	return mounts
}

func mountsOf(d *USBDevice, mounts []Mount) []Mount {
	var own []Mount
	for _, m := range mounts {
		if d.hasDisk(m.Disk) {
			own = append(own, m)
		}
	}
	return own
}

// runsMacOS reports whether macOS itself is running from these mounts.
func runsMacOS(mounts []Mount) bool {
	for _, m := range mounts {
		if m.Path == "/" || strings.HasPrefix(m.Path, "/System/Volumes/") {
			return true
		}
	}
	return false
}

func diskutil(ctx context.Context, r Runner, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := r.Run(ctx, binDiskutil, args...); err != nil {
		return fmt.Errorf("diskutil %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// unmountAll unmounts every volume in mounts, disk by disk. With force it
// falls back to a forced unmount when a disk is busy.
func unmountAll(ctx context.Context, r Runner, mounts []Mount, force bool) error {
	var failed error
	done := map[string]bool{}
	for _, m := range mounts {
		if done[m.Disk] {
			continue
		}
		done[m.Disk] = true
		err := diskutil(ctx, r, "unmountDisk", m.Disk)
		if err != nil && force {
			err = diskutil(ctx, r, "unmountDisk", "force", m.Disk)
		}
		if err != nil {
			failed = err
		}
	}
	return failed
}
