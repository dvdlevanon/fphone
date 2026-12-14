#!/bin/sh
# Bring up USB networking to the phone (temporary, no system config files).
# Phone = 172.16.42.1 (set by the Nura image), PC = 172.16.42.2.
# Finds the interface by the phone's USB ID, not by name (name depends on the port).
# Undone automatically when the cable is unplugged.
set -eu

USB_ID="18d1:d001"     # Nura USB network gadget (lsusb shows it as "Nexus 4 (fastboot)")
PC_IP="172.16.42.2/16"
PHONE_IP="172.16.42.1"

iface=""
for d in /sys/class/net/*; do
	n=$(basename "$d")
	props=$(udevadm info -q property "$d" 2>/dev/null) || continue
	vid=$(printf '%s\n' "$props" | sed -n 's/^ID_VENDOR_ID=//p')
	pid=$(printf '%s\n' "$props" | sed -n 's/^ID_MODEL_ID=//p')
	if [ "$vid:$pid" = "$USB_ID" ]; then iface=$n; break; fi
done

if [ -z "$iface" ]; then
	echo "No USB network interface for $USB_ID. Is the phone booted and plugged in? (lsusb)" >&2
	exit 1
fi
echo "Phone interface: $iface"

if ip -4 addr show dev "$iface" | grep -q " ${PC_IP%/*}/"; then
	echo "Already configured."
else
	sudo ip link set "$iface" up
	sudo ip addr add "$PC_IP" dev "$iface"
fi

if ping -c 1 -W 3 "$PHONE_IP" >/dev/null; then
	echo "Phone reachable: ssh user@$PHONE_IP"
else
	echo "Interface up, but $PHONE_IP does not answer ping (yet?)." >&2
	exit 1
fi
