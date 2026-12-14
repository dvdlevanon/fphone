# Device facts: PinePhone Pro (measured)

Collected 2026-12-11 over SSH from the Nura v26.06 Phosh image, with `tools/phone-survey.sh` (read-only, no root).
Everything here was read from the running phone unless marked otherwise.

## SoC, memory
- Device tree: `pine64,pinephone-pro`, `rockchip,rk3399`. Kernel 7.0.0 (package `linux-postmarketos-rockchip` 7.0.14-r0: **unverified, probably wrong**: v26.06 `device-pine64-pinephonepro` 8-r1 depends on `linux-pine64-pinephonepro` 7.0 (megi-based), which reports 7.0.0; our bare image runs that), device package `device-pine64-pinephonepro` 8-r1.
- CPU: 4× Cortex-A53 at most **1.008 GHz** + 2× Cortex-A72 at most **1.5 GHz** (RK3399S limits, from cpufreq). Governor `schedutil`.
- GPU: Panfrost, devfreq 200–**600 MHz** (kernel rejects the 800 MHz step: "OPP not supported by regulators").
- RAM 3854 MB; swap is 5.6 GB zram (zstd).

## Thermal
- CPU passive trip points **65 °C and 68 °C** (throttling starts here), critical 95 °C. GPU passive at 75 °C.
- Idle, while charging: CPU ~54 °C. That leaves only ~11 °C of headroom before throttling, which matches "gets hot, then slow".

## Battery and charging
- Gauge `rk818-battery`: design 3000 mAh; gauge thinks full = 2916 mAh (gauge estimate, not a capacity test). Health "Good".
- Charge current 1.2 A (CC), charge voltage 4.3 V. USB-C port in sink/device role, 5 V / 2 A, no USB PD negotiated.
- The reboot during the Phosh test was the battery running empty (3.1–3.3 V, ~1%, charger off). See `landscape.md`.

## Storage
- `mmcblk1` = microSD. `mmcblk2` = eMMC, 115.2 GB (manfid 0xd6, dated 04/2022). `mtdblock0` = 16 MB SPI flash (likely holds the bootloader; **unverified**).
- ⚠️ **The eMMC is not empty.** It has two partitions (122 MB + 1.9 GB), and the kernel says its GPT was written for a 2 GB disk (`GPT:4194303 != 241663999`): a ~2 GB image was written there at some point (factory image?). Contents not inspected.
- The SD bus ran at 50 MHz (high-speed mode, ~25 MB/s max) in an earlier boot log.

## Display, input, sensors, camera, audio
- DSI panel 720×1440; DP output present (disconnected). Backlight 0–51.
- Input: Goodix touchscreen, gpio-keys (power), adc-keys (volume), vibrator, headphone jack detect.
- Sensors (IIO): stk3310 (light/proximity), af8133j (magnetometer), mpu6500 (accelerometer/gyro).
- Cameras: rkisp1 ISP with **imx258** (rear) and **ov8858** (front), dw9714 focus motor, white flash LED. Hardware video decode (rkvdec, hantro) and RGA present.
- Audio: rt5640 codec, simple-card. Phosh image runs PulseAudio.

## Wireless
- Wi-Fi/BT: Broadcom BCM43455 over SDIO (brcmfmac). Connected at 5 GHz, 540 Mbit/s. Not rfkill-blocked.
- Modem: Quectel EG25-G (`2c7c:0125`), firmware `EG25GGBR07A08M2G`, carrier config `Volte_OpenMkt-Commercial-CMCC`. ModemManager sees it; state `failed: sim-missing` (no SIM in).
- `eg25-manager.service` **crashed** (SIGSEGV, 6 restarts, then gave up) on this boot. The modem still shows up. Cause unknown.

## Boot and console
- Kernel cmdline: `console=ttyS2,115200`. So the **kernel serial console runs at 115200**, not 1500000. The bootloader's baud is still **unverified**.
- `graphical.target` reached 17.9 s into userspace; the long "boot" total is `systemd-time-wait-sync` (no RTC time until NTP).
- USB gadget `g1` is configured, but the port is in charger/sink mode (`udc: not attached`), so no USB networking now.

## Other errors seen (Phosh image)
- `gnome-calls` crashed once; the on-screen keyboard unit ("Stevia") failed to start several times before the session settled.
- Unclean shutdown left the journal and `/boot` FAT dirty (from the empty-battery reboot).
- Missing optional firmware: `goodix_1158_cfg.bin` (touch config), `brcmfmac43455-sdio.pine64,pinephone-pro.bin` (Wi-Fi board file; generic one used).

## Boot chain (researched 2026-12-11)
- RK3399 boot ROM order: **SPI → eMMC → SD**. https://wiki.pine64.org/wiki/RK3399_boot_sequence, https://tow-boot.org/devices/pine64-pinephonePro.html
- PinePhone Pros bought after end of July 2022 ship **Tow-Boot in SPI** (ours: ordered March 2023). https://wiki.pine64.org/wiki/PinePhone_Pro
  - Hold **Volume Down** before and during the 2nd vibration → boot from SD (LED aqua).
  - Hold **Volume Up** before and during the 2nd vibration → **USB Mass Storage**: the eMMC shows up on the PC as a USB disk (LED blue). https://tow-boot.org/devices/pine64-pinephonePro.html
- On the running phone: kernel log `efi: EFI v2.8 by Das U-Boot`, so U-Boot-based firmware booted the OS via EFI. This is consistent with Tow-Boot but does not prove it.
- Two documented ways to write the eMMC: dd from an SD-booted Linux to `/dev/mmcblk2`, or Tow-Boot USB Mass Storage + dd from the PC to the whole disk (not a partition). https://wiki.pine64.org/wiki/PinePhone_Pro
- Recovery if it goes wrong: boot a known-good SD (Volume Down, or RE to skip SPI and eMMC), or Maskrom (RE + USB, `2207:330c`).
- **Unverified:** whether the Nura image carries its own bootloader at sector 64, and how that interacts with Tow-Boot in SPI. SPI is tried first, so Tow-Boot should win.
- Known issue: the eMMC sometimes fails to initialise. https://gitlab.com/postmarketOS/pmaports/-/issues/1424 (not read).

## Battery drain + suspend (measured 2026-12-13, GNOME Mobile on eMMC, from previous-boot journals)
- **Suspend barely saves power.** Default `mem_sleep` = `[s2idle] deep` (s2idle selected; `deep` offered, **untested**).
  - Dec 11–12: s2idle 21:18 → 04:15 (6.95 h): gauge cap 2590 → 150 mAh ≈ **~350 mA average while "suspended"**.
  - Dec 12–13: s2idle 20:31 → 00:59 (4.46 h): cap 1832 → 206 mAh ≈ **~365 mA**.
  - Awake, screen blanked, idle: **~400–550 mA** discharge. Full battery (gauge f=2708 mAh) ≈ 5–7 h either way.
- **Battery % is wrong after suspend.** The rk818 gauge doesn't count during suspend, then corrects from voltage on resume
  (e.g. dl=96 → rl=6). Displayed dsoc then lags (54% shown at v≈3.35 V) until the "voltage extreme low" check
  jumps it to 0 → upower/kernel power-off. Expect sudden shutdowns at a "healthy" displayed %.
- Cut-off: kernel power-off at v≈3.0 V (`lower power yet, power off system! v=3014, c=-1749, dsoc=1`, during boot on an empty battery).
- Health per driver: charge_full 2916000 / design 3000000 µAh, health=Good. Charging ~1.4–1.7 A at 5 V/2 A.
- `sleep-inhibitor` (pkg sleep-inhibitor-1.25-r2) blocks suspend while an SSH session is open or apk runs;
  it used 13.5 min CPU over 7 h 40 min.
- Implication for F-Phone: real battery life needs working `deep` suspend (or much lower s2idle draw) + modem wake-ups;
  this is kernel/device territory (see Decisions: software first), but the shell must drive suspend well.

## Cameras (2026-12-14, own image, kernel from Nura v26.06)
- Front OV8858 → ISP0 (`/dev/media0`, selfpath `/dev/video1`): **works** (1632x1224 → 960x720 XR24 via media-ctl + v4l2-ctl).
  Raw output is dark + green (no 3A: nothing sets exposure / white balance).
- Rear IMX258 (+ dw9714 focus, sgm3140 flash) → ISP1 (`/dev/media1`, `/dev/video5`): **works** (2026-12-14),
  libcamera `cam -c 2` 30 fps on our bare image (fresh SD boot), also after front use and after a deep suspend.
  Same kernel as Phosh (`linux-pine64-pinephonepro` 7.0-r3, identical build), same modules.
  - Earlier on the long-running eMMC boot (hours up, many deep-suspend cycles): **zero frames**, ISP1 interrupt
    count stuck at 0, even via libcamera. Not reproduced; trigger unknown. If seen again: check `grep rkisp
    /proc/interrupts` (IRQ 76 / ff924000), then reboot.
  - Our raw V4L2 rear path (`play/cam`, own media-ctl wiring) fails with ENOLINK ("link has been severed"):
    our bug (pad formats), not hardware. Use libcamera.
