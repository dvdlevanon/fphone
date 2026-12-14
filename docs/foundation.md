# Foundation

## Step 0: who can own the layer below F-Phone? (checked 2026-12-11)

"Layer below" = device glue (kernel + patches, firmware, modem power, audio routing, udev), a boot setup Tow-Boot
can load, and a maintained distro. Only distros that ship this for the PinePhone Pro are real options.

| Distro | PinePhone Pro | Latest activity seen | Notes |
|---|---|---|---|
| **Nura** (ex-postmarketOS) | yes, "community" category | v26.06 images dated 20261211 | Build tool pmbootstrap; systemd or OpenRC; images: https://images.nura.eco/bpo/v26.06/pine64-pinephonepro/ |
| **Mobian** (Debian) | yes, Debian "1st tier" device | weekly images 2026-12-06; stable 13.0 (Trixie) 2025-10-13 | https://images.mobian.org/rockchip/weekly/ ; Debian wiki: "installer images have not worked since January 2025", power management "TODO". Init: **unverified** (Debian default is systemd). |
| **Arch Linux ARM / DanctNIX** | yes, incl. a **barebone** image | last GitHub release 2025-12-24; moved to Codeberg (not checked) | https://github.com/dreemurrs-embedded/Pine64-Arch/releases ; needs Tow-Boot in SPI. Current activity **unverified**. |
| **mobile-nixos** | listed "Supported", mainline | no dates on page | https://mobile.nixos.org/devices/pine64-pinephonepro.html ; Tow-Boot in SPI required; boot partition updated manually. Activity **unverified**. |
| Fedora (Mobility SIG) | unclear | — | Wiki points to a COPR for PinePhones; Pro support not confirmed. |
| openSUSE | unclear | — | HCL page refused automated access. |

Others on the stale PINE64 list (last edited 2025-05-16, https://wiki.pine64.org/wiki/PinePhone_Pro_Software_Releases):
Manjaro ARM, Gentoo (overlays only), GloDroid (Android), LuneOS, Nemo, Rhino, Ubuntu Touch 20.04, Kali. Not evaluated.

Not checked yet for any distro: whether it ships its own modem/audio/udev glue or borrows Nura's; how they build images.

## Step 0, pass 2: device glue, build, minimal image (checked 2026-12-13)

| | Kernel (PinePhone Pro) | Modem / audio glue | Build tool | Minimal (no UI) image | Activity |
|---|---|---|---|---|---|
| **Nura** | `linux-pine64-pinephonepro` 7.0-r3, "Mainline kernel for the pinephone pro" (**on our phone**) | own: `device-pine64-pinephonepro` 8-r1 pulls `eg25-manager`, `alsa-ucm-conf`, `soc-rockchip-rk3399` (**on our phone**) | pmbootstrap | UI "none" (pmOS feature; **unverified for Nura**) | v26.06 images 20261211 |
| **Mobian** | own `rockchip-linux` repo, LTS mainline + patches; newest `mobian/6.18.67-1` 2026-12-07 | `rockchip-support` repo (6 commits); package contents **not found** | mobian-recipes (`build.sh`) | none published (phosh / plasma-mobile / lomiri only) | weekly 20261213; "best effort, expected to break"; one rockchip image for all devices |
| **DanctNIX** | PPP kernel package **not found** (packages dir blocked by anti-bot); PineTab2 kernel 7.3.8 | **not found** | `arch-pine64-build` (updated 2026-11-29) | **yes: "Barebone (shell only)"** in release 20260904 | packages commit 2026-12-12; last release 2026-09-04 |
| **mobile-nixos** | pine64-org/linux `ppp-6.17-20251127`, 6.17.9 (bumped 2026-11-10) | own: eg25-manager on by default, `pine64-alsa-ucm`, firmware dir | nix-build (disk image may need an aarch64 host) | **not found** | device dir: 2026-11, then 2025-10 |

Sources: phone (`apk info`, `uname -r`); https://salsa.debian.org/Mobian-team/devices/kernels/rockchip-linux/-/tags ;
https://images.mobian.org/rockchip/weekly/ ; https://wiki.debian.org/Mobian/Porting ;
https://codeberg.org/DanctNIX/Pine64-Arch/releases ; https://codeberg.org/DanctNIX ;
https://mobile.nixos.org/devices/pine64-pinephonepro.html ;
https://github.com/mobile-nixos/mobile-nixos/commits/development/devices/pine64-pinephonepro

Init: Nura offers systemd (we run it). Mobian, Arch, NixOS: systemd is their distro default, **not confirmed** on these pages.
Open: who carries PPP glue in DanctNIX and Mobian; whether pmbootstrap UI "none" + systemd works for this device.

## pmbootstrap setup (2026-12-13)
- **Decision (David): base = Nura.** pmbootstrap 3.13.0 from Arch `pacman` (URL gitlab.nura.eco/nura/pmbootstrap).
- Everything project-local: config `pine/pmbootstrap_v3.cfg`, work `pine/work/` (both gitignored). Always run via
  `tools/pmb` (passes `-c`); nothing in `~/.config` or `~/.local`. (An old 2023 pmbootstrap work dir exists in
  `~/.local/var/pmbootstrap`; not ours, untouched.)
- **gitlab.nura.eco is slow (~47 KB/s) and drops transfers after ~10–16 min**, so a full or even all-branch shallow
  clone of pmaports fails. Working method: `git init` + `git fetch --depth=1` of `main` (7m42s) then `v26.06` (1m26s),
  one at a time; 18 MB. `main` is needed (pmbootstrap reads `channels.cfg` from `origin/main`).
- Done by hand instead of `pmbootstrap init` (interactive): wrote `work/version` = `9` and mode 700 (same as init does,
  `pmb/config/init.py`), then `pmbootstrap config device|ui|service_manager|user`.
- Config: device `pine64-pinephonepro`, UI **console** (David; `none` has no NetworkManager), systemd, user `user`,
  kernel stable, ssh_keys off. `tools/pmb status` → Channel systemd-v26.06, systemd: yes.
- v26.06 recipes match the tested images: `linux-pine64-pinephonepro` 7.0-r3, `device-pine64-pinephonepro` 8-r1.
- UI "none" = no UI package at all (pmb code), console = `postmarketos-base-ui` + NetworkManager + dnsmasq + wireless-tools.
- **Not done yet:** chroot setup (needs sudo, David runs), image build.

## First bare image build (2026-12-13) — `make chroot` + `make image`, not flashed
- `make chroot` 12 s; `make image` ~2.5 min (15:35–15:37). Asks sudo + phone `user` password.
- Output: `pine/work/chroot_native/home/pmos/rootfs/pine64-pinephonepro.img`, 1387 MB (sparse, ~711 MB on disk), root-owned.
  GPT: p1 `pmOS_boot` FAT32 487M (EFI System), p2 `pmOS_root` ext4 898M.
- Rootfs: 428 packages, 688 MB. Installed meta: postmarketos-base(-systemd), device-pine64-pinephonepro(+nonfree-firmware),
  postmarketos-ui-console, audio backend **pulseaudio**, Wi-Fi **wpa_supplicant**, sudo-rs, fonts (droid, twemoji), lang.
- **Bootloader question answered for our image:** sector 64 is all zeros → no Rockchip idbloader in the image;
  Tow-Boot (SPI) + EFI boot partition only.
- sshd: on (checked in recipes: base depends on `openssh-server-pam`; preset `enable sshd.service`;
  firewall rule `50_sshd.nft`; pmbootstrap only disables with `--no-sshd`). Build log: sshd.service symlink created,
  `authorized_keys` copied (David's `id_rsa.pub`).
- Build warning: "Firewall is enabled, but may not work (couldn't determine if kernel supports nftables)". Unverified on device.
- **USB networking (from recipes, unverified on device):** `postmarketos-base-ui` ships NetworkManager connection
  `USB_Networking` with phone IP **172.16.42.1/16**; PC gets 172.16.42.2 by DHCP; `usb-moded.service` enabled.
  → first-boot access without Wi-Fi: USB cable + `ssh user@172.16.42.1`.
