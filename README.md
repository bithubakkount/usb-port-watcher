# usbguard

A macOS background service that keeps USB drives unmounted until you approve them.

## What it does

- **USB drives:** a new drive is unmounted and you are asked about it. Allowing it needs an administrator password, which macOS asks for itself. Refused drives are ejected.
- **Keyboards, network adapters, hubs and everything else:** you get a notification. They are **not blocked**.

Approved drives are remembered by vendor, product and serial number. A drive without a serial number is asked about every time.

## Limits

- macOS mounts a new drive before the service can react, so it is readable for a moment.
- A malicious device can copy the IDs and serial number of an approved one.
- A drive that macOS itself is running from is always allowed.

## Use

    go build -o usbguard . && ./usbguard -list   # show devices, change nothing
    sudo ./install.sh                            # install or update
    sudo usbguard -uninstall                     # remove the service

Settings: `/etc/usbguard/config.yaml`. Log: `/var/log/usbguard.log`.

To forget all approved drives:

    sudo rm /var/db/usbguard/auth.db
    sudo launchctl kickstart -k system/com.usbguard.daemon

## Tests

    go test -race ./...

The tests simulate a Mac's command output, so they also run on Linux.
