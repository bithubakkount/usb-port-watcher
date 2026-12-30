#!/bin/bash

echo "Testing USB detection on macOS..."
echo "================================="
echo ""

# Method 1: system_profiler
echo "Method 1: Using system_profiler"
echo "-------------------------------"
system_profiler SPUSBDataType -detailLevel basic | grep -E "Product ID:|Vendor ID:|Manufacturer:|Speed:|Location ID:|Serial Number:" | head -30

echo ""
echo "Method 2: Using ioreg (alternative)"
echo "-----------------------------------"
ioreg -p IOUSB -l | grep -E "USB Product Name|USB Vendor Name|USB Serial Number" | head -20

echo ""
echo "Method 3: Using diskutil for storage devices"
echo "---------------------------------------------"
diskutil list external

echo ""
echo "If you see USB devices listed above, detection will work."