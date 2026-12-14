# Landscape: existing Linux phone UIs on the PinePhone Pro

Device: PinePhone Pro Explorer Edition, booting from microSD.
Images: Nura v26.06 prebuilt, https://images.nura.eco/bpo/v26.06/pine64-pinephonepro/
(offered UIs as of 2026-12-09: gnome-mobile, phosh, plasma-mobile, sxmo-de-sway).

## Sxmo (sxmo-de-sway, build 20261127-0803)

Tried by David before this survey; no measurements taken.

- UI is not sized for a small screen.
- Navigation leans on the volume and power buttons; awkward and slow.
- Touch, the phone's main input, is barely used.

Verdict: skipped.

## Phosh (build 20261211-0842, SanDisk Extreme Pro 64GB SD)

Tried 2026-12-11.

- **Very slow.** Typing outran the screen; every app took a long time to open.
- **Apps don't work together.** After taking a photo, the image viewer did not show it; David had to browse to `~/Pictures` and open it by hand.
- **Camera** image very dark; no visible way to raise brightness or exposure.
- **Firefox** very slow to load pages.
- **Got hot quickly.**
- **Turned off suddenly and rebooted** after a while. Cause: **empty battery**. The previous boot's last
  `rk818-bat` kernel log shows 3.1–3.3 V at about 1% charge while drawing ~0.9 A. Not heat.
- Measured over SSH at idle, 15 min after boot, while charging: 771 MB RAM used of 3854, load ~0.4,
  CPU 54 °C. Biggest processes by virtual size: pulseaudio, phosh, chatty, kgx, phoc, gnome-calls.
- The SD card bus runs at 50 MHz (`mmc1: Bus speed = 50000000Hz`), about 25 MB/s at most, so a fast
  card helps less inside the phone than in the PC's reader.

### Retest from eMMC (same build, 2026-12-11)
- **Better, but still slow.** Every app takes 1–2 s to open, even the third time (no warm start).
- **Camera** (GNOME Snapshot on libcamera, rkisp1 ISP) still very dark. libcamera has tuning files for both
  sensors (`imx258.yaml`, `ov8858.yaml`), so the cause is unknown. Snapshot used 42.8 s of CPU in 2m55s of use.
- **Software** (GNOME Software) showed an error. The log only has "no plugin could handle listing distro upgrades"; which error David saw is unknown.
- Full idle baseline: `docs/baselines/phosh-v26.06-emmc/` (summary in `docs/baselines/README.md`).
- No thermal throttling seen during use (all cooling devices at state 0, CPU ~58 °C).
- Modem can't be tested without a SIM.

Verdict: better from eMMC, still too slow to be a daily driver.

## Plasma Mobile (build 20261211-0845, eMMC)

Tried 2026-12-11.

- **Slower than Phosh**, by feel.
- Switching between dark and light mode took several seconds.
- **The on-screen keyboard dropped characters** when David typed the Wi-Fi password at normal speed.
- With the mistyped password, Wi-Fi kept spinning for 4+ minutes. No "wrong password" error was shown.
- David's verdict: "KDE all over again"; he dislikes KDE on the desktop too.

## GNOME Mobile (build 20261211-0838, eMMC)

Tried 2026-12-11.

- **The on-screen keyboard covered the login screen**, so David had to guess what he was tapping.
- Typing outran the phone, as in every UI tested.
- After use: "still slow the same way" as Phosh and Plasma.
- Measured right after boot with nothing opened: 12.5 % CPU busy at "idle" (GNOME Software indexing in the background),
  and the whole login-screen session (47 processes, second gnome-shell) still running after login. Details: `docs/baselines/README.md`.

## Comparison

All on Nura v26.06, PinePhone Pro, eMMC (Sxmo on SD). Numbers: `docs/baselines/README.md`.

| | Sxmo | Phosh | Plasma Mobile | GNOME Mobile |
|---|---|---|---|---|
| Feel | button-driven, not touch | slow, typing outruns it | slower than Phosh | slow, like Phosh |
| Keyboard | — | lags | **drops keys** | **covers login field** |
| App integration | — | poor (camera → gallery) | — | — |
| Idle CPU | — | 1.5 % | 3.3 % | 12.5 % |
| Toolkit / session | sway + scripts | GTK4 / GNOME services | Qt / KDE + Xwayland | GTK4 / full GNOME + GDM |
| Usable as daily phone | no | no | no | no |

Not tested: modem (no SIM), battery life (phone was always charging), suspend.

## Conclusion (Phase 1)

Every UI was slow in the same way: **typing outran the phone in all of them**. So the problem lies in the shared stack,
not in one UI. What we saw supports David's hypothesis that these UIs are desktop stacks squeezed onto a phone:
desktop toolkits, 40–55 session services, background work at idle, a login session that never exits, and
slow window creation even for apps that are already running.

Other causes are real but are not F-Phone's target (see "Software first" in `ideas.md`): camera image processing,
modem tooling (`eg25-manager` crashing), suspend/battery, and the missing app ecosystem.

## Takeaways for F-Phone

- **Touch first.** Every action must be reachable by touch; hardware buttons are shortcuts, never the main path. (From Sxmo.)
- **Input must never lag.** Touch and keyboard feedback come first, ahead of any app work. (From Phosh.)
- **Apps share data by default.** A photo from the camera shows up in the gallery without the user hunting for files: a shared media service, not folders. (From Phosh.)
- **Re-opening an app must be instant.** In Phosh the closed apps' processes were *still running*
  (Calculator, Clocks, Maps found resident), yet re-opening took 1–2 s. So process start isn't the only cost:
  creating and drawing the window is slow too (exact cause **unverified**). F-Phone: keep app state resident
  (frozen via cgroup freezer) **and** keep re-showing a window cheap. (From Phosh.)
- **The keyboard never hides what you're typing into.** The layout must make room for it. (From GNOME Mobile.)
- **Never drop input.** A keyboard that loses keystrokes when you type fast is broken, not slow. (From Plasma.)
- **Fail fast and say why.** A wrong Wi-Fi password should give a clear error within seconds, not an endless spinner. (From Plasma.)
- **Idle means idle.** No background indexing or a leftover login session burning CPU after boot. Anything in the background must be visible and justified. (From GNOME Mobile, Plasma.)
- **Heat and power are features.** Track temperature and power use from day one. (From Phosh.)
