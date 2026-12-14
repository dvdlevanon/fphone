#!/bin/sh
# Usage: ssh user@PHONE sh -s < tools/phone-survey.sh > survey.txt
# Strips IMEI/device id/SSID so output can be shared.
# Read-only survey of the phone. No root, no changes.
s() { echo; echo "===== $*"; }
r() { echo "\$ $*"; sh -c "$*" 2>&1; }

s SYSTEM
r 'cat /proc/device-tree/model; echo; cat /proc/device-tree/compatible | tr "\0" " "; echo'
r 'grep -E "PRETTY|VERSION_ID" /etc/os-release; uname -a'
r 'cat /proc/cmdline'
r 'uptime; cat /proc/uptime'
r 'systemd-analyze 2>&1 | head -3'
r 'systemd-analyze blame 2>&1 | head -15'
r 'systemctl --failed --no-pager'
r 'timedatectl 2>&1'
r 'apk info 2>/dev/null | wc -l; apk policy device-pine64-pinephonepro linux-postmarketos-rockchip 2>&1 | head -10'
r 'ls /boot; ls /boot/dtbs* 2>/dev/null | head'

s CPU_MEM
r 'lscpu 2>/dev/null || grep -E "processor|CPU part" /proc/cpuinfo'
r 'for p in /sys/devices/system/cpu/cpufreq/policy*; do echo "$p cpus=$(cat $p/related_cpus) cur=$(cat $p/scaling_cur_freq) min=$(cat $p/scaling_min_freq) max=$(cat $p/scaling_max_freq) hwmax=$(cat $p/cpuinfo_max_freq) gov=$(cat $p/scaling_governor) avail=\"$(cat $p/scaling_available_frequencies)\""; done'
r 'cat /sys/devices/system/cpu/cpu*/cpuidle/state*/name 2>/dev/null | sort | uniq -c'
r 'free -m; cat /proc/swaps; cat /sys/block/zram*/comp_algorithm 2>/dev/null'
r 'cat /proc/pressure/cpu /proc/pressure/memory /proc/pressure/io 2>/dev/null'
r 'ps -eo pid,user,rss,pcpu,comm --sort=-rss 2>/dev/null | head -25 || top -bn1 | head -30'

s POWER
r 'for d in /sys/class/power_supply/*; do echo "-- $d"; grep -H . $d/* 2>/dev/null | grep -v uevent | sed "s|$d/||"; done'
r 'cat /sys/class/typec/*/data_role /sys/class/typec/*/power_role /sys/class/typec/*/power_operation_mode 2>/dev/null'
r 'ls /sys/class/typec/ 2>/dev/null'

s THERMAL
r 'for z in /sys/class/thermal/thermal_zone*; do echo "$z $(cat $z/type) temp=$(cat $z/temp) policy=$(cat $z/policy) mode=$(cat $z/mode 2>/dev/null)"; for t in $z/trip_point_*_temp; do echo "   $(basename $t)=$(cat $t) $(cat ${t%_temp}_type)"; done; done'
r 'for c in /sys/class/thermal/cooling_device*; do echo "$c $(cat $c/type) cur=$(cat $c/cur_state)/$(cat $c/max_state)"; done'

s GPU_DISPLAY
r 'lsmod 2>/dev/null | grep -iE "panfrost|rockchip|drm|mali" || cat /proc/modules | grep -iE "panfrost|drm"'
r 'for d in /sys/class/devfreq/*; do echo "$d cur=$(cat $d/cur_freq) max=$(cat $d/max_freq) gov=$(cat $d/governor) avail=\"$(cat $d/available_frequencies)\""; done'
r 'ls /dev/dri; for c in /sys/class/drm/card*-*; do echo "$c status=$(cat $c/status) modes=$(cat $c/modes | tr "\n" " ")"; done'
r 'cat /sys/class/backlight/*/brightness /sys/class/backlight/*/max_brightness'

s STORAGE
r 'lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINTS,MODEL'
r 'df -h / /boot 2>&1'
r 'for m in /sys/class/mmc_host/mmc*/mmc*; do echo "$m type=$(cat $m/type) name=$(cat $m/name) date=$(cat $m/date 2>/dev/null) manfid=$(cat $m/manfid)"; done'
r 'cat /sys/kernel/debug/mmc*/ios 2>&1 | head -5'
r 'mount | grep -E " / | /boot "'

s NETWORK
r 'ip -o -4 addr'
r 'nmcli -t general; nmcli -t -f device,type,state device; nmcli -t -f active,signal,freq,rate dev wifi 2>/dev/null | grep "^yes"'
r 'rfkill list 2>/dev/null || for r in /sys/class/rfkill/*; do echo "$r $(cat $r/name) type=$(cat $r/type) soft=$(cat $r/soft) hard=$(cat $r/hard)"; done'
r 'systemctl is-active sshd NetworkManager ModemManager eg25-manager bluetooth 2>&1'
r 'ls /sys/kernel/config/usb_gadget/ 2>&1; cat /sys/class/udc/*/state 2>&1'

s MODEM
r 'mmcli -L 2>&1'
r 'mmcli -m any 2>&1 | head -60 | grep -viE "imei|equipment id|device id"'
r 'lsusb 2>&1'
r 'journalctl -b -u eg25-manager --no-pager 2>&1 | tail -20'

s INPUT_SENSORS_CAMERA_AUDIO
r 'grep -E "^N:|^H:" /proc/bus/input/devices'
r 'ls /sys/bus/iio/devices/ 2>/dev/null; for d in /sys/bus/iio/devices/iio:device*; do echo "$d $(cat $d/name)"; done'
r 'ls /dev/video* /dev/media* 2>&1; for v in /sys/class/video4linux/*; do echo "$v $(cat $v/name)"; done'
r 'cat /proc/asound/cards'
r 'pactl info 2>&1 | grep -E "Server Name|Default S"'

s ERRORS
r 'journalctl -b -p err --no-pager 2>&1 | tail -40'
r 'journalctl -b -k -p warning --no-pager 2>&1 | tail -40'
r 'journalctl --disk-usage; journalctl --list-boots --no-pager'
