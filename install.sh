#!/bin/bash
set -e
if [ "$EUID" -ne 0 ]; then 
    echo "Please run as root (sudo ./install.sh)"
    exit 1
fi

APP_NAME="usbguard"
INSTALL_DIR="/usr/local/bin"
CONFIG_DIR="/etc/usbguard"
LOG_DIR="/var/log/usbguard"
DB_DIR="/var/db/usbguard"

mkdir -p "$CONFIG_DIR" "$LOG_DIR" "$DB_DIR"

# Build the binary
go build -o "$APP_NAME" .

# Copy binary
cp "$APP_NAME" "$INSTALL_DIR/"
chmod 755 "$INSTALL_DIR/$APP_NAME"

# Copy config if it exists locally, otherwise create default
if [ -f config.yaml ]; then
    cp config.yaml "$CONFIG_DIR/"
else
    cat > "$CONFIG_DIR/config.yaml" << 'EOF'
scan_interval: 2
auto_approve: []
auth_db_path: "/var/db/usbguard/auth.db"
block_unknown_devices: true
log_all_access: true
show_desktop_notifications: true
EOF
fi

chmod 600 "$CONFIG_DIR/config.yaml"

# Install launchd service
"$INSTALL_DIR/$APP_NAME" -install

echo "Installation complete!"