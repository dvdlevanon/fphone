#!/bin/sh
# Copy our package recipes (pkgs/) into the pmaports clone as pmaports/fphone/,
# rendering *.in templates with secrets/wifi.env. The copy lives in gitignored pine/work.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
dst="$root/pine/work/cache_git/pmaports/fphone"
secrets="$root/secrets/wifi.env"

[ -f "$secrets" ] || { echo "Missing $secrets (WIFI_SSID=..., WIFI_PSK=...)" >&2; exit 1; }

rm -rf "$dst"
mkdir -p "$dst"
cp -r "$root"/pkgs/. "$dst"/

# Render templates: APKBUILD.in -> APKBUILD (python: safe for any characters in the PSK)
find "$dst" -name '*.in' | while read -r tpl; do
	python3 -I - "$secrets" "$tpl" <<'EOF'
import sys, shlex
env = {}
for line in open(sys.argv[1]):
    line = line.strip()
    if line and not line.startswith("#") and "=" in line:
        k, v = line.split("=", 1)
        env[k] = shlex.split(v)[0] if v else ""
tpl = sys.argv[2]
s = open(tpl).read()
for k, v in env.items():
    s = s.replace(f"@{k}@", v)
if "@WIFI_" in s:
    sys.exit(f"unfilled placeholder in {tpl}")
out = tpl[:-3]
open(out, "w").write(s)
EOF
	rm "$tpl"
done

# Keep the pmaports clone's git status clean
grep -qx 'fphone/' "$root/pine/work/cache_git/pmaports/.git/info/exclude" 2>/dev/null ||
	echo 'fphone/' >> "$root/pine/work/cache_git/pmaports/.git/info/exclude"

echo "Synced: $(ls "$dst" | tr '\n' ' ')"
