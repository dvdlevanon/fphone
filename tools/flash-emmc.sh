#!/bin/sh
# Flash the built image to the phone's eMMC exposed by Tow-Boot USB Mass Storage
# (hold Volume Up at power-on, LED blue). David runs this; it is never run automatically.
# Usage: tools/flash-emmc.sh /dev/sdX
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
img="$root/pine/work/chroot_native/home/pmos/rootfs/pine64-pinephonepro.img"
dev="${1:-}"

die() { echo "REFUSING: $*" >&2; exit 1; }

[ -n "$dev" ] || die "give the target, e.g. tools/flash-emmc.sh /dev/sdd (see lsblk)"
[ -b "$dev" ] || die "$dev is not a block device"
case "$dev" in /dev/nvme*|/dev/mmcblk*) die "$dev is never a target" ;; esac
[ -f "$img" ] || die "no image at $img (make image)"

model=$(lsblk -dno MODEL "$dev" | sed 's/ *$//')
tran=$(lsblk -dno TRAN "$dev")
size=$(lsblk -dbno SIZE "$dev")
[ "$model" = "UMS disk 0" ] || die "$dev model is '$model', expected 'UMS disk 0'"
[ "$tran" = "usb" ] || die "$dev is not on USB ($tran)"
[ "$size" -gt 100000000000 ] && [ "$size" -lt 130000000000 ] || die "$dev size $size is not ~115G"
if lsblk -no MOUNTPOINTS "$dev" | grep -q .; then die "$dev has mounted partitions"; fi

echo "Image:  $img"
echo "sha256: $(sha256sum "$img" | cut -c1-12)…"
echo
lsblk -o NAME,SIZE,MODEL,TRAN,MOUNTPOINTS "$dev"
echo
printf 'This ERASES %s. Type the device name (e.g. %s) to continue: ' "$dev" "$(basename "$dev")"
read -r answer
[ "$answer" = "$(basename "$dev")" ] || die "answer did not match"

time sudo dd if="$img" of="$dev" bs=4M status=progress conv=fsync
sync
echo "Done. Unplug, power off (hold power), boot with no buttons."
