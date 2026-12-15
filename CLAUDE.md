# F-Phone (`fphone`): project memory

Living file. Update it as we go: progress, decisions, verified facts. Keep it short.

## Working style (David)
- Short answers, interactive, step by step; confirm each step worked before moving on.
- Never guess: verify (docs, `--help`, the device) or mark **unverified**.
- Ask before anything destructive. Before any `dd`/format: show `lsblk`, get explicit confirmation of the target.
- Never touch `/dev/nvme*`. SD card shows as `/dev/mmcblk0` (built-in reader) or `/dev/sdb` (USB reader); confirm with `lsblk` every time. eMMC flashing OK (David approved), but still show `lsblk` and get confirmation; in UMS mode the eMMC shows up as a ~115G `UMS disk 0`.
- **Never run `dd` yourself.** Give David the command; he runs it.
- Images live in `nura-images/` (gitignored). Verify each against Nura's published `.sha256` before flashing.
- Explain hardware actions (switches, serial cable, opening the phone) before doing them.
- Never commit secrets (Wi-Fi PSK, keys, tokens).
- Naming: brand F-Phone; code/binaries/paths `fphone` (`fphone-shell`, `/etc/fphone/`).

## Vision (not current work)
Phone-native Linux OS on Nura (ex-postmarketOS): one Go `fphone-shell` owning DRM/KMS + input, event-driven;
declarative app UIs rendered by the shell; sandboxed app processes; versioned core-service interfaces;
AI-friendly app spec; AI only with explicit consent. Accounts: any provider (Gmail allowed, never forced), routed per capability (mail ≠ photo backup); see `docs/ideas.md`. Target users: early adopters/idealists → easy migration from Android (or live sync alongside an Android phone); other sources via plugins, not built by us. Out-of-scope ideas go to `docs/ideas.md`.

## Hardware
PinePhone Pro Explorer Edition (RK3399S, 4GB, 128GB eMMC, EG25-G modem). Discontinued Aug 2025.
- eMMC (115 GB) = main install, our image (flashed via Tow-Boot UMS). The original ~2 GB contents were overwritten 2026-12-11. Boot from microSD (top slot) by holding **Volume Down** at power-on.
- Battery was deep-drained, recovered via Maskrom charging (RE button, `lsusb` 2207:330c). Watch for resets.
- Serial: UART via headphone jack, privacy switch 6 OFF; cable must be **3.3V**; kernel console is `ttyS2,115200` (from cmdline); bootloader baud unverified.

## Phases
1. Survey existing UIs → `docs/landscape.md`  ✅ done 2026-12-11
2. Foundation knowledge ✅ done 2026-12-13 (Nura; pmbootstrap via `tools/pmb` + Makefile; bare console image built, flashed, baselined) → `docs/foundation.md`
3. Bare image we can live with ✅ (paused 2026-12-13) → `docs/build.md`, `docs/inventory.md`
   a. ✅ 2026-12-13 Wi-Fi baked in (`pkgs/fphone-dev-wifi`, secret in `secrets/wifi.env`), sleep-inhibitor masked (`pkgs/fphone-tweaks`), NTP synced; SSH over Wi-Fi works. Next build: permanent MAC (already in recipe).
   b. ✅ 2026-12-13 Inventory report: `docs/inventory/bare-console-wifi-1.html` (open in browser; `make inventory` / `make report`, notes in `docs/inventory/notes.json`). David: most of it stays; may revisit.
4. Power on bare Nura ✅ (paused 2026-12-14, waiting for SIM) → `docs/power.md` (results + open software checklist). Deep ≈ 78–88 mA modem on, ≈ 56 mA modem off, Wi-Fi ≈ 0.
   a. Trustworthy measurement method (on-phone logger: voltage, current, gauge counter, suspend/resume), validated.
   b. Measure each state: awake screen on/off, s2idle, deep, modem on/off. Fix suspend first. Must not drain.
   Side experiment (← **current**, throwaway): `typer`, a single app with on-screen keyboard that prints what you type. Learn DRM/KMS drawing + evdev touch, check input latency. Not product design.
5. Capabilities one by one, each with a "works" check + power cost: ModemManager, calls/SMS (SIM ordered 2026-12-13), audio, sensors, BT…
6. Dev loop tooling (deploy, fphone-hello, serial, QEMU) → `docs/devloop.md`
Rule: one change at a time, measured before/after, recorded; every flashed image named + checksummed.
Stop at the end of each phase for David's go-ahead.

## Verified facts
- 2026-12-09: v26.06 prebuilt UIs for `pine64-pinephonepro`: **gnome-mobile, phosh, plasma-mobile, sxmo-de-sway**
  (https://images.nura.eco/bpo/v26.06/pine64-pinephonepro/). Latest builds dated 20261204. Edge has the same 4.
- Device category on https://nura.eco/install/ appears to be **community** (inferred from page layout).
- wiki.nura.eco blocks automated fetches (Anubis); device wiki known-issues not read yet.
- Default prebuilt login: `user` / `147147`. sshd disabled on prebuilt images.

## Decisions
- **Software first** (David): don't try to solve hardware support; build the phone-native software half and keep the hardware layer thin/portable (Nura + mainline) so F-Phone can move to better devices.
- **No hardware-specific code in F-Phone** (David): only generic kernel interfaces (DRM/KMS, evdev, IIO, power_supply, ModemManager…). Device specifics stay in the kernel/Nura device package.
- **Responsiveness first** (David): F-Phone must keep up like Android/iOS; input must never lag. Set measurable latency targets later (`docs/ideas.md`).
- systemd (not OpenRC).
- 2026-12-13: **Base distro = Nura** (David), after Phase 2 step 0 comparison (`docs/foundation.md`).
- ~~Stay on SD cards~~ → 2026-12-11: **eMMC is the main install** (flashed via Tow-Boot USB Mass Storage, Volume Up). SanDisk Extreme Pro SD = rescue card (boot with Volume Down).

- Phase 1: **Sxmo skipped** (David tried it, "very bad"; no measurements). Order: Phosh → Plasma Mobile → GNOME Mobile.
- Phase 1 notes: David does not care about boot time; skip it.
- SD cards: old card flashed Phosh in 113s (27 MB/s); new **SanDisk Extreme Pro 64GB** in 30.7s (100 MB/s, xz-bound). Use the Extreme Pro. Wrap flash commands in `time`.
- eMMC via Tow-Boot UMS (USB 2.0, 480M): Phosh flash took **4m54s** (10.5 MB/s effective; final fsync ~2 min). Slower than the SD reader.

## Progress log
- 2026-12-09: Repo started. Phase 1 step 1 done (UI list above). Sxmo already tried (20261127 image).
- 2026-12-09: Phone with no SD blinks red (meaning unknown, not verified). Host saw **no USB events at all**,
  even after a Maskrom attempt → suspect a charge-only cable. **Blocked:** testing cables with David's daily
  phone as a known data device (watch `lsusb` diff while plugging each). Next: find a data cable → Maskrom
  (`2207:330c`) → record Sxmo idle numbers → flash Phosh.
- 2026-12-11: Resolved. Cable that worked with the Pixel (`18d1:4ee1`) also got the PinePhone into
  **Maskrom (`2207:330c`)** → old cable was the problem. Phone charging in Maskrom.
- 2026-12-11: Phosh tried (notes in `docs/landscape.md`): very slow, poor app integration, hot, and a
  **sudden power-off + reboot** (cause unknown: battery or heat? needs checking). Next: Plasma Mobile.
- 2026-12-11: SSH into Phosh image works: `ssh user@192.168.1.223` (David's `id_rsa`; sshd enabled by hand).
  **Reboot cause found:** previous boot's last rk818-bat log: v=3137–3287 mV, c=-876 mA, dsoc=1% →
  battery ran **empty** (brown-out), not heat. Now 15% and charging (~1.4 A from a 5V/2A source).
  Idle: CPU 54°C, 771 MB RAM used, load ~0.4. SD bus runs at **50 MHz** (high-speed, ~25 MB/s max, not UHS),
  per kernel log `mmc1: Bus speed = 50000000Hz`. Clock/RTC wrong at boot (journal shows Jun 21).
  Plan: charge to full before judging more UIs.
- 2026-12-11: Full read-only survey via SSH → `docs/device.md`; script `tools/phone-survey.sh`
  (strips IMEI/SSID). Highlights: CPU throttles at 65 °C (idle 54 °C); eMMC not empty; eg25-manager
  segfaults; modem OK (no SIM). The Phosh session was on the **old 29 GB card** (mmcblk1 29.1G, manfid 0x12),
  not the Extreme Pro.
- 2026-12-11: **Decision: move to eMMC** (David: data on the phone is disposable). Research (sources in
  `docs/device.md`): boot ROM order SPI → eMMC → SD; units after July 2022 ship **Tow-Boot in SPI**
  (wiki.pine64.org/wiki/PinePhone_Pro). Tow-Boot: Volume Down = boot SD, **Volume Up = USB Mass Storage
  (LED blue)** exposing eMMC to the PC (tow-boot.org/devices/pine64-pinephonePro.html). Kernel log says
  "EFI v2.8 by Das U-Boot" (Tow-Boot is U-Boot based; consistent, not proof). Plan: UMS → David dd's to
  the whole eMMC device from PC → boot with no buttons.
- 2026-12-11: **Phosh booted from eMMC** (no SD, no buttons). Root `/dev/mmcblk2p2` auto-resized to 114.8G,
  HS200. SSH: `ssh user@192.168.1.137` (new IP; sshd enabled + key copied by hand again). 2 min after boot:
  CPU 50 °C, 756 MB RAM used, battery 37% charging.
- 2026-12-11: Phosh on eMMC: "better but still slow"; 1–2 s per app launch even warm; camera still dark;
  Software app error (unidentified). Needs a SIM for modem tests (optional Phase 1 step).
- 2026-12-11: Phosh baseline captured → `docs/baselines/` (tools: `tools/phone-survey.sh`, `tools/phone-baseline.sh`).
  Next: flash Plasma Mobile to eMMC (UMS, Volume Up) and run the same baseline.
- 2026-12-11: `tools/phone-baseline.sh` extended: full process list + owning apk package, running services →
  unit file → package, UI meta-package deps. Goal: diff each UI against **bare Nura (UI none)** from Phase 3
  = the F-Phone floor. (Phosh run predates this; its per-package data is missing.)
- 2026-12-11: Plasma Mobile tried: slower than Phosh, OSK drops keys, Wi-Fi spins forever on bad password. No SSH/baseline yet.
- 2026-12-11: Plasma baseline captured (first run with package attribution; works). Comparison in `docs/baselines/README.md`.
- 2026-12-11: GNOME Mobile baseline (clean, nothing opened): 12.5% idle CPU (gnome-software + glycin), GDM greeter session (47 procs) stays alive after login.
- 2026-12-11: **Phase 1 complete.** GNOME Mobile "slow the same way". Conclusion + comparison table in `docs/landscape.md`. Modem/battery/suspend untested.
- 2026-12-13: Battery drained in ~5–7 h. Cause: s2idle suspend draws ~350 mA (≈ awake). Gauge % wrong after resume → sudden power-off. Details in `docs/device.md`. `deep` suspend untested.
- 2026-12-13: **Own bare image built + flashed** (pmbootstrap, UI console, systemd, `make image`; dd to eMMC via UMS 2m17s). Reached over **USB networking** (`make usbnet` then `make ssh`, phone 172.16.42.1, no Wi-Fi). Baseline in `docs/baselines/console-v26.06-emmc/`: 17 services, 40 MB anon RAM, ~1% idle CPU, 41.7 °C. No ModemManager in this image.
- 2026-12-13: Image bare-console-wifi-1 flashed (`dd` 2m18s): joins Wi-Fi on boot, `ssh user@192.168.1.157` (DHCP; MAC per-flash random until next build). Boot 4.7 s kernel + 18.9 s userspace. Flash now via `tools/flash-emmc.sh /dev/sdX` (David runs; refuses non-UMS targets).
- 2026-12-14: Power paused (deep ≈ 78–88 mA modem on, 56 mA modem off, Wi-Fi ≈ 0; checklist in `docs/power.md`). **typer experiment works** (`play/typer/`, Go, raw DRM dumb buffer + evdev, no libraries): keys line up, David: "light and fast". Build: `cd play/typer && CGO_ENABLED=0 GOARCH=arm64 go build -o typer .`, scp, `sudo ./typer`.
- 2026-12-14: typer v2: double buffer + vsync page flip, RAM shadow, glyph cache, redraw only changed rows, hold-to-repeat. Lift→drawn 10–38 ms (grew with text) → **~1 ms**; lift→on screen avg 28.5 → **~8 ms** (= vblank wait; excludes touch-controller scan + panel). Lesson for the shell: redraw only what changed, cost must never grow with content.

- 2026-12-14: Front-camera raw experiment (`camera-raw/`, gitignored; own CLAUDE.md there): 2 blind rounds vs Pixel. A single raw frame + simple pipeline (LSC, WB, CCM, Reinhard) reached David's "good" set; desktop tools/AI not needed. Recipe for the phone app: `camera-raw/PROMPT-for-camera-app-session.md`. Rankings may change; resumable.

- 2026-12-14: Camera play (`play/cam/`, throwaway). Front OV8858 works; rear IMX258 gives no frames (ISP1 IRQ 0, hardware support). Own V4L2 pipeline and libcamera's processed output were both poor. **Raw test settled it:** a single 33 ms raw frame (`rawgrab`), processed on the PC, was rated "good" next to the Pixel in a blind test. **The hardware is fine; the software is the problem.** Recipe + hardware numbers: `camera-raw/PROMPT-for-camera-app-session.md` (gitignored: shows David's face).

- 2026-12-14: Rear camera WORKS on our image (fresh SD boot; earlier eMMC failure = stuck state, not reproduced). Now: **generic camera** = libcamera + our tuning files `play/cam/tuning/rkisp1/{ov8858,imx258}.yaml` (adds BLC, CCM, gamma, denoise, sharpen; upstream files lack them), loaded via `LIBCAMERA_IPA_CONFIG_PATH`. `lcgrab` rewritten: viewfinder + still stream, still on stdin "s". **Open:** still size stays small (1632x1224 / 1048x780) despite asking for the largest; Go app not yet switched to lcgrab+tuning; rear has no CCM. Phone: Phosh on eMMC, our image on SD (192.168.1.133).

- 2026-12-14: Blind test (gallery `play/cam/compare/generic/`): **recipe #42 beat libcamera ISP** (stock and our tuning, all EVs). Decision: keep the CPU recipe, made **generic**: `livegrab`/`rawgrab`/`develop` read black level, LSC, CCM from the libcamera tuning yaml (`lcgrab/tuning.h`, file found by sensor model), CFA order/sizes/gain range/rotation from libcamera. No sensor constants in code (`ov8858_calib.h` now unused). Regression vs #42: JPEG-vs-JPEG diff 0.0012. Front live ~60 ms/frame, rear ~86 ms; photo develop front 2.8 s, rear (13 MP) 4.0 s. `cam app` has a front/rear switch. Rear: black = libcamera default 64 (checked on raw), no CCM yet.
- 2026-12-15: Browser research (Chromium chosen, Ladybird long-term bet) + Test 1: stock Chromium 158 in `cage` on Panfrost runs full screen, sharp, touch scroll/tap fine; ~320 MB RAM for one page. → `docs/browser.md`.

## Resume here (2026-12-15)
- **Phone now: our image on eMMC** (rebuilt 2026-12-15 with permanent Wi-Fi MAC b4:8c:9d:7e:25:8f), **`ssh user@192.168.1.194` (fixed: router reservation)**. Phosh gone; SD still has the older image + camera tools. **Browser (current):** stock Chromium in `cage` works well (David: "not bad at all"); details + run commands in `docs/browser.md`. Next: heavier sites/video, then Ladybird.
- **Camera (paused 2026-12-15, David moved on):** everything in `docs/camera.md`. Postponed: hardware vs software 2x2 blind test with the Pixel. Camera tools are on the SD image (boot with Volume Down).
- (Older) Phone: **our image bare-console-wifi-1 on eMMC** (UI console, systemd, sshd + David's key, dev Wi-Fi,
  sleep-inhibitor masked). `ssh user@192.168.1.157` (DHCP). Fallback: USB cable + `make usbnet` + `make ssh`.
- Build: `make image` → David flashes with `tools/flash-emmc.sh /dev/sdX` (UMS, Volume Up). See `docs/build.md`.
- Inventory: `docs/inventory/bare-console-wifi-1.html`. Power paused (checklist in `docs/power.md`). Now: `typer` experiment. Next image: permanent Wi-Fi MAC (in recipe).
- Gotcha: after reboot `mem_sleep` is s2idle again; tests use the one-line command in `docs/power.md`.
- Ask before committing.
