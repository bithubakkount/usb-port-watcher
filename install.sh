#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"

if [ "$EUID" -ne 0 ]; then
    echo "Please run as root (sudo ./install.sh)"
    exit 1
fi

CONFIG=/etc/usbguard/config.yaml

# sudo usually drops the folders where Go is installed
export PATH="$PATH:/usr/local/go/bin:/opt/homebrew/bin:/usr/local/bin"
command -v go >/dev/null || { echo "Go is not installed: https://go.dev/dl/"; exit 1; }

# Build as the user who called sudo, not as root
if [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != root ]; then
    sudo -u "$SUDO_USER" -H env PATH="$PATH" go build -o usbguard .
else
    go build -o usbguard .
fi

mkdir -p /etc/usbguard /var/log/usbguard /usr/local/bin
install -d -m 700 /var/db/usbguard
install -o root -g wheel -m 755 usbguard /usr/local/bin/usbguard

if [ -f "$CONFIG" ]; then
    echo "Keeping your settings in $CONFIG"
else
    install -o root -g wheel -m 600 config.yaml "$CONFIG"
fi

/usr/local/bin/usbguard -install
echo "Installation complete. Log: /var/log/usbguard.log"
