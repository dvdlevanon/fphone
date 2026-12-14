#!/bin/sh
# Read-only inventory of a running phone: processes, systemd units, packages, kernel modules.
# No root needed. Output: tab-separated sections, parsed by tools/inventory-report.py.
# Usage: ssh user@PHONE sh -s < tools/phone-inventory.sh > docs/inventory/<image>.tsv
export LC_ALL=C
clean() { tr '\t\n' '  '; }

echo "#META"
printf 'date\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf 'uptime_s\t%s\n' "$(cut -d' ' -f1 /proc/uptime)"
printf 'kernel\t%s\n' "$(uname -r)"
printf 'os\t%s\n' "$(. /etc/os-release; echo "$PRETTY_NAME")"
printf 'hostname\t%s\n' "$(hostname)"
printf 'clk_tck\t%s\n' "$(getconf CLK_TCK 2>/dev/null || echo 100)"
printf 'mem_total_kb\t%s\n' "$(awk '/MemTotal/{print $2}' /proc/meminfo)"
printf 'mem_avail_kb\t%s\n' "$(awk '/MemAvailable/{print $2}' /proc/meminfo)"

echo "#PROC"
# pid ppid uid comm state threads rss_kb cpu_ticks kthread unit argv0 cmdline
for d in /proc/[0-9]*; do
	pid=${d#/proc/}
	[ -r "$d/stat" ] || continue
	stat=$(cat "$d/stat" 2>/dev/null) || continue
	# comm is in parens and may contain spaces: split after the last ')'
	comm=$(printf '%s' "$stat" | sed 's/^[0-9]* (\(.*\)) [A-Za-z] .*/\1/')
	rest=$(printf '%s' "$stat" | sed 's/.*) //')
	set -- $rest
	state=$1 ppid=$2 flags=$7 utime=${12} stime=${13}
	kthread=0
	[ $(( flags & 0x00200000 )) -ne 0 ] && kthread=1
	uid=$(awk '/^Uid:/{print $2}' "$d/status" 2>/dev/null)
	threads=$(awk '/^Threads:/{print $2}' "$d/status" 2>/dev/null)
	rss=$(awk '/^VmRSS:/{print $2}' "$d/status" 2>/dev/null)
	unit=$(sed -n 's/^0::\(.*\)/\1/p' "$d/cgroup" 2>/dev/null | sed 's#.*/##')
	cmd=$(tr '\0' ' ' < "$d/cmdline" 2>/dev/null | clean)
	argv0=$(tr '\0' '\n' < "$d/cmdline" 2>/dev/null | head -1)
	printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
		"$pid" "$ppid" "$uid" "$(printf '%s' "$comm" | clean)" "$state" "${threads:-0}" "${rss:-0}" \
		"$((utime + stime))" "$kthread" "$unit" "$argv0" "$cmd"
done

echo "#USERS"
awk -F: '{print $3"\t"$1}' /etc/passwd

echo "#UNITS"
# unit load active sub enabled fragment description
systemctl list-units --all --no-legend --no-pager --plain --type=service,socket,timer,path,mount,swap,target 2>/dev/null |
while read -r u load active sub desc; do
	en=$(systemctl is-enabled "$u" 2>/dev/null | head -1)
	frag=$(systemctl show -P FragmentPath "$u" 2>/dev/null)
	printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$u" "$load" "$active" "$sub" "${en:-}" "$frag" "$(printf '%s' "$desc" | clean)"
done

echo "#EXEC"
# unit -> first ExecStart binary
systemctl list-units --all --no-legend --no-pager --plain --type=service 2>/dev/null | awk '{print $1}' |
while read -r u; do
	p=$(systemctl show -P ExecStart "$u" 2>/dev/null | sed -n 's/.*path=\([^ ;]*\).*/\1/p' | head -1)
	[ -n "$p" ] && printf '%s\t%s\n' "$u" "$p"
done

echo "#OWNERS"
# path -> owning apk package, for every unit file and exec path and process argv0
{
	systemctl list-units --all --no-legend --no-pager --plain 2>/dev/null | awk '{print $1}' |
		while read -r u; do systemctl show -P FragmentPath "$u" 2>/dev/null; systemctl show -P ExecStart "$u" 2>/dev/null | sed -n 's/.*path=\([^ ;]*\).*/\1/p'; done
	for d in /proc/[0-9]*; do tr '\0' '\n' < "$d/cmdline" 2>/dev/null | head -1; done
} | grep '^/' | sort -u | while read -r f; do
	r=$(readlink -f "$f" 2>/dev/null || echo "$f")
	o=$(apk info -qW "$r" 2>/dev/null | head -1)
	printf '%s\t%s\n' "$f" "${o:-}"
done

echo "#PKGS"
# name version origin installed_size description repo-tag
awk -F: '
	/^P:/{p=substr($0,3)} /^V:/{v=substr($0,3)} /^o:/{o=substr($0,3)}
	/^I:/{i=substr($0,3)} /^T:/{t=substr($0,3)} /^m:/{m=substr($0,3)}
	/^$/{ if(p!="") printf "%s\t%s\t%s\t%s\t%s\t%s\n",p,v,o,i,t,m; p=v=o=i=t=m="" }
	END{ if(p!="") printf "%s\t%s\t%s\t%s\t%s\t%s\n",p,v,o,i,t,m }
' /lib/apk/db/installed
echo "#WORLD"
tr ' ' '\n' < /etc/apk/world

echo "#MODULES"
# name size refcount users
awk '{print $1"\t"$2"\t"$3"\t"$4}' /proc/modules
