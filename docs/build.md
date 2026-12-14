# Building the F-Phone image

## Flow
1. `make pkgs`: `tools/sync-pkgs.sh` copies `pkgs/*` into `pine/work/cache_git/pmaports/fphone/` (pmbootstrap scans
   every subfolder of pmaports, `pmb/core/pkgrepo.py`). `*.in` templates are rendered with `secrets/wifi.env`.
   The rendered copy and the built packages stay in gitignored `pine/work/`; `fphone/` is in the clone's `.git/info/exclude`.
2. `make image` (runs `make pkgs` first): `pmbootstrap install`. Config `extra_packages = fphone-dev-wifi,fphone-tweaks,fphone-dev-tools`,
   so pmbootstrap builds them and installs them into the image.
3. Flash: Tow-Boot UMS (Volume Up, LED blue) → David runs `dd` to the ~115G `UMS disk 0` (confirm with `lsblk`).
4. Reach the phone: `make usbnet` + `make ssh` (USB, 172.16.42.1), or over Wi-Fi.

## Secrets
- `secrets/wifi.env` (gitignored, mode 600): `WIFI_SSID=`, `WIFI_PSK=`. Dev only; ends up in the image and in
  `pine/work/packages`. Never commit, never put in docs.

## Our packages (`pkgs/`)
| Package | What | Why |
|---|---|---|
| `fphone-dev-wifi` | NetworkManager keyfile `/etc/NetworkManager/system-connections/fphone-dev-wifi.nmconnection` (WPA-PSK, autoconnect) | SSH without a cable; needed for battery tests |
| `fphone-tweaks` | masks `sleep-inhibitor.service` | biggest process on bare console (22 MB); blocks suspend while SSH is open |
| `fphone-dev-tools` | meta: depends `v4l-utils` | camera pipeline inspection (media-ctl, v4l2-ctl); dev image only |

## Images
| Name | Date | sha256 (first 12) | Contents |
|---|---|---|---|
| bare-console-1 | 2026-12-13 | 2652f3e3ea7d | UI console, systemd, sshd + David's key. Baseline: `docs/baselines/console-v26.06-emmc/` |
| bare-console-wifi-1 | 2026-12-13 | 2bc8777c3ed0 | + fphone-dev-wifi, fphone-tweaks (sleep-inhibitor masked) |
