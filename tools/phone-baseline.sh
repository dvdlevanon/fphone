#!/bin/sh
# Idle baseline metrics for comparing UIs / F-Phone builds. Read-only, no root.
# Usage: ssh user@PHONE sh -s < tools/phone-baseline.sh > baseline.txt
# Sections: META BOOT PACKAGES_DISK MEMORY CPU_IDLE_60s FREQ_THERMAL POWER GRAPHICS_SESSION UI_PACKAGES PROCESSES_FULL SERVICES_PACKAGES
# Leave the phone untouched (screen on or off, note which) while it runs (~70 s).
s() { echo; echo "===== $*"; }

s META
date -u; uptime; cat /proc/uptime
grep PRETTY /etc/os-release; uname -r
echo "screen_brightness=$(cat /sys/class/backlight/*/brightness)/$(cat /sys/class/backlight/*/max_brightness)"
echo "root_dev=$(awk '$2=="/"{print $1}' /proc/mounts)"

s BOOT
systemd-analyze 2>&1 | head -2
systemd-analyze critical-chain graphical.target --no-pager 2>&1 | head -25
echo "units_active=$(systemctl list-units --state=active --no-legend --no-pager | wc -l)"
echo "services_running=$(systemctl list-units --type=service --state=running --no-legend --no-pager | wc -l)"
echo "user_services_running=$(systemctl --user list-units --type=service --state=running --no-legend --no-pager 2>/dev/null | wc -l)"
systemctl list-units --type=service --state=running --no-legend --no-pager | awk '{print "  sys  "$1}'
systemctl --user list-units --type=service --state=running --no-legend --no-pager 2>/dev/null | awk '{print "  user "$1}'

s PACKAGES_DISK
echo "packages=$(apk info 2>/dev/null | wc -l)"
df -h / /boot 2>&1
du -sh /usr 2>/dev/null

s MEMORY
grep -E "MemTotal|MemFree|MemAvailable|Buffers|^Cached|Shmem:|AnonPages|Slab|KernelStack|PageTables|SwapTotal|SwapFree" /proc/meminfo
echo "processes=$(ls -d /proc/[0-9]* | wc -l) threads=$(cat /proc/loadavg | cut -d' ' -f4)"
echo "-- top 30 processes by RSS (kB): pid rss pss? name"
for p in /proc/[0-9]*; do
  n=$(cat $p/comm 2>/dev/null) || continue
  r=$(awk '/^VmRSS/{print $2}' $p/status 2>/dev/null)
  [ -n "$r" ] && echo "$r ${p#/proc/} $n"
done | sort -rn | head -30
echo "-- total RSS of all user-owned processes (kB, double-counts shared)"
for p in /proc/[0-9]*; do [ "$(stat -c %U $p 2>/dev/null)" = "$(id -un)" ] && awk '/^VmRSS/{print $2}' $p/status 2>/dev/null; done | awk '{s+=$1} END{print s}'

s CPU_IDLE_60s
# whole-system CPU use over 60 s, from /proc/stat
read _ u n sy i io irq sirq st _ < /proc/stat; t1=$((u+n+sy+i+io+irq+sirq+st)); b1=$((t1-i-io))
c1=$(grep -E "^ctxt" /proc/stat | cut -d' ' -f2); in1=$(grep -E "^intr" /proc/stat | cut -d' ' -f2)
for p in /proc/[0-9]*; do echo "${p#/proc/} $(cut -d' ' -f14,15 $p/stat 2>/dev/null) $(cat $p/comm 2>/dev/null)"; done > /tmp/.b1
sleep 60
read _ u n sy i io irq sirq st _ < /proc/stat; t2=$((u+n+sy+i+io+irq+sirq+st)); b2=$((t2-i-io))
c2=$(grep -E "^ctxt" /proc/stat | cut -d' ' -f2); in2=$(grep -E "^intr" /proc/stat | cut -d' ' -f2)
echo "cpu_busy_pct=$(awk "BEGIN{printf \"%.2f\", 100*($b2-$b1)/($t2-$t1)}")  (of all 6 cores)"
echo "context_switches_per_s=$(( (c2-c1)/60 ))  interrupts_per_s=$(( (in2-in1)/60 ))"
echo "-- processes using CPU during the 60 s (ticks, 100/s)"
for p in /proc/[0-9]*; do echo "${p#/proc/} $(cut -d' ' -f14,15 $p/stat 2>/dev/null)"; done | while read pid a b; do
  old=$(awk -v p=$pid '$1==p{print $2+$3}' /tmp/.b1); [ -n "$old" ] && [ -n "$a" ] || continue
  d=$((a+b-old)); [ $d -gt 0 ] && echo "$d $pid $(cat /proc/$pid/comm 2>/dev/null)"
done | sort -rn | head -20
rm -f /tmp/.b1
cat /proc/pressure/cpu /proc/pressure/memory /proc/pressure/io 2>/dev/null

s FREQ_THERMAL
for p in /sys/devices/system/cpu/cpufreq/policy*; do echo "$(basename $p) cur=$(cat $p/scaling_cur_freq)"; done
for d in /sys/class/devfreq/*; do echo "gpu cur=$(cat $d/cur_freq)"; cat $d/trans_stat 2>/dev/null | tail -2; done
for z in /sys/class/thermal/thermal_zone*; do echo "$(cat $z/type)=$(cat $z/temp)"; done
for c in /sys/class/thermal/cooling_device*; do echo "$(cat $c/type) $(cat $c/cur_state)/$(cat $c/max_state)"; done
echo "-- cpu time in each frequency since boot (policy4 = big cores, 10ms units)"
cat /sys/devices/system/cpu/cpufreq/policy4/stats/time_in_state 2>/dev/null
cat /sys/devices/system/cpu/cpufreq/policy0/stats/time_in_state 2>/dev/null

s POWER
cd /sys/class/power_supply/rk818-battery && for f in status capacity voltage_now current_now charge_full charge_full_design; do echo "$f=$(cat $f)"; done
echo "note: current_now is battery current; while charging it is not the system's power use"
cd /sys/class/power_supply && for d in *; do echo "$d online=$(cat $d/online 2>/dev/null)"; done

s GRAPHICS_SESSION
echo "XDG_SESSION_TYPE=$XDG_SESSION_TYPE"
ls /run/user/$(id -u)/ 2>/dev/null | grep -E "wayland|pipewire|pulse|bus"
for p in phoc phosh gnome-session-binary; do pid=$(pidof $p | cut -d' ' -f1); [ -n "$pid" ] && echo "$p pid=$pid threads=$(ls /proc/$pid/task | wc -l) rss_kB=$(awk '/^VmRSS/{print $2}' /proc/$pid/status) fds=$(ls /proc/$pid/fd 2>/dev/null | wc -l)"; done
grep -l -e renderD128 -e "/dev/dri/card" /proc/[0-9]*/maps 2>/dev/null | wc -l | sed 's/^/processes_mapping_gpu=/'

s UI_PACKAGES
apk info 2>/dev/null | grep -E "^(postmarketos|nura)-ui-" || echo "(no ui meta-package found)"
for u in $(apk info 2>/dev/null | grep -E "^(postmarketos|nura)-ui-"); do echo "-- $u depends:"; apk info -R $u 2>/dev/null | tail -n +2; done

s PROCESSES_FULL
# pid user rss_kB exe owning_package cmdline (exe falls back to argv0 when not readable without root)
own() { [ -n "$1" ] && [ -e "$1" ] && apk info --who-owns "$1" 2>/dev/null | sed -n 's/.* is owned by //p' | head -1; }
for p in /proc/[0-9]*; do
  pid=${p#/proc/}; [ -r $p/status ] || continue
  r=$(awk '/^VmRSS/{print $2}' $p/status 2>/dev/null); [ -z "$r" ] && continue   # skip kernel threads
  u=$(stat -c %U $p 2>/dev/null)
  e=$(readlink $p/exe 2>/dev/null); [ -z "$e" ] && e=$(tr '\0' '\n' < $p/cmdline 2>/dev/null | head -1)
  case "$e" in /*) ;; *) e2=$(command -v "$e" 2>/dev/null); [ -n "$e2" ] && e=$e2;; esac
  c=$(tr '\0' ' ' < $p/cmdline 2>/dev/null | cut -c1-100)
  echo "$pid|$u|$r|$e|$(own "$e")|$c"
done | sort -t'|' -k3 -rn
echo "kernel_threads=$(for p in /proc/[0-9]*; do grep -q '^VmRSS' $p/status 2>/dev/null || echo; done | wc -l)"

s SERVICES_PACKAGES
# unit|scope|unit_file|owning_package
for scope in system user; do
  f=""; [ $scope = user ] && f="--user"
  systemctl $f list-units --type=service --state=running --no-legend --no-pager 2>/dev/null | awk '{print $1}' | while read u; do
    fp=$(systemctl $f show -P FragmentPath "$u" 2>/dev/null)
    echo "$u|$scope|$fp|$(own "$fp")"
  done
done
echo "-- enabled unit files (system)"
systemctl list-unit-files --state=enabled --no-legend --no-pager 2>/dev/null | awk '{print "  "$1}'
