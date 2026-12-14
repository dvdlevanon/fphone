# Baselines

Measured snapshots of existing UIs, to compare F-Phone builds against. Each folder holds:
- `survey.txt`: hardware/software survey (`tools/phone-survey.sh`, strips IMEI and SSID)
- `baseline.txt`: idle metrics over 60 s (`tools/phone-baseline.sh`)

Re-run: `ssh user@PHONE sh -s < tools/phone-baseline.sh > baseline.txt` (leave the phone untouched for ~70 s).

## Summary

| Metric | Phosh (2026-12-11) | Plasma Mobile (2026-12-11) | GNOME Mobile (2026-12-11) | Bare console (2026-12-13) |
|---|---|---|---|---|
| Root fs used / packages | 2.3 GB / 1153 | 2.9 GB / 1265 | 2.1 GB / 1143 | 0.66 GB / 428 |
| Time to graphical.target (userspace) | 13.1 s | 12.6 s | 10.3 s | n/a (boot never finished: waits for time sync, no internet) |
| Running services (system + user) | 30 + 55 | 27 + 39 | 31 + 52 | 17 + 0 |
| Processes / threads | 265 / 617 | 238 / 491 | 331 / 901 | 187 / 196 |
| RAM: anon pages / available | 1.2 GB / 1.8 GB | 0.76 GB / 2.2 GB | 0.80 GB / 2.3 GB | **0.04 GB** / 3.4 GB |
| Shell RSS | phoc 122 MB + phosh 177 MB | kwin 237 MB + plasmashell 336 MB | gnome-shell 234 MB (+ 210 MB login-screen copy) | none (tty only) |
| Idle CPU (60 s) | 1.5 % | 3.3 % | 12.5 % (background work, see below) | 1.3 % (≈ half is the measuring script itself) |
| Context switches / interrupts per s | 409 / 643 | 1837 / 2819 | 2491 / 3285 | 443 / 755 |
| CPU temp at idle | 50.5 °C | 53.9 °C | see baseline.txt | 41.7 °C |

Both runs are on Nura v26.06, from eMMC, screen on, charging, Wi-Fi connected, no SIM. Idle power was not measured.
- **Phosh:** 13 min after boot, brightness 15/51. Apps David had opened were still running (Maps 612 MB RSS, Software, Mobile Settings, Calls, Clocks, Calculator), so its RAM figure is inflated.
- **Plasma:** 9 min after boot, brightness 17/51. Settings (Wi-Fi page) and the terminal were open. Settings itself used 1.28 s of CPU during the 60 s window. The motion sensor interrupt (`irq/85-inv_mpu`) was busy, likely from auto-rotate polling (**unverified**).
- **GNOME Mobile:** 5 min after boot, **nothing opened** (cleanest run). Still not idle:
  - GNOME Software was working in the background (10 s of CPU), with two `glycin-image-rs` image decoders (17 s of CPU),
    probably app icons/screenshots (**unverified**). The image decoders run sandboxed in bubblewrap + seccomp:
    prior art for F-Phone sandboxing.
  - **The GDM login screen session stays alive after login:** 47 processes owned by `gdm-greeter` (~1 GB RSS summed,
    double-counts shared memory) including a second gnome-shell, chatty, goa-daemon, wireplumber, portals.
- Plasma also runs **Xwayland** and GNOME's `goa-daemon`.

- **Bare console** (our own pmbootstrap build, UI `console`, 2026-12-13): 5 min after boot, brightness 17/51, tty console,
  **no Wi-Fi**, reached over USB networking (172.16.42.1), powered from the PC's USB port. 17 system services:
  avahi-daemon, dbus-broker, eg25-manager, getty@tty1, NetworkManager, rtkit-daemon, serial-getty@ttyS2,
  sleep-inhibitor, sshd, systemd-{journald,logind,nsresourced,oomd,timesyncd,udevd}, user@10000, wpa_supplicant.
  Biggest RSS: sleep-inhibitor 22 MB (python), NetworkManager 16 MB. **ModemManager is not installed** (eg25-manager
  powers the modem, but nothing talks to it). Not in this image either: upower, bluetooth, iio-sensor-proxy, polkit, udisks2, tuned.
  So of the 25 shared services, these come from the UI images, not the base.

## Shared system services (both UIs) = candidate Nura base layer
ModemManager, NetworkManager, avahi-daemon, bluetooth, dbus-broker, flatpak-system-helper, hkdm, iio-sensor-proxy,
polkit, rtkit-daemon, serial-getty@ttyS2, sleep-inhibitor, sshd, systemd-{journald,logind,nsresourced,oomd,timesyncd,udevd},
tuned, tuned-ppd, udisks2, upower, user@, wpa_supplicant (25).
Only Phosh: accounts-daemon, apk-polkit-server, fwupd, greetd, timedated. Only Plasma: plasma-mobile.
So nearly all of the difference is in the **user session**, not system services. Bare Nura (UI none, Phase 3) will show which of the 25 come from the base and which are pulled in by the UI images.

The Plasma run has per-process and per-service package attribution (`PROCESSES_FULL`, `SERVICES_PACKAGES`); the Phosh run predates it.
