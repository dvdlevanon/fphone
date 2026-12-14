# Power

## Goal
Sleep almost all the time; wake instantly for calls, SMS, pushed messages, timers. Measurement tools must never cause
wake-ups themselves (log at suspend/resume and while already awake).

## Suspend on the PinePhone Pro: facts (2026-12-13)
- Linux offers two suspend modes here: `mem_sleep` = `[s2idle] deep` (s2idle selected by default, **on our phone**).
  - **s2idle**: processes frozen, devices suspended, CPUs in their deepest idle state, but the SoC, its clocks and RAM
    stay fully powered. Savings depend on every driver's runtime power management.
  - **deep** (suspend to RAM): additionally hands over to the firmware (TF-A, via PSCI) which powers down the CPU
    clusters and PLLs, puts RAM in self-refresh and lets the PMIC drop rails. Wake only via configured wake interrupts.
- megi (PPP kernel developer), 2023, lab PSU, orange-pi-6.3 kernel:
  - **deep: 177 mW ≈ 65 h standby**; s2idle: 1250 mW ≈ 9.2 h (860 mW after DRAM freq scaling); idle awake, display off ≈ 1500 mW.
    https://xnux.eu/log/081.html , https://xnux.eu/log/083.html
  - 177 mW assumes the modem kept in its own sleep: stock modem firmware, megi's modem-power driver, **adb on the modem
    disabled** (adb enabled blocks modem sleep, **+50 mW**). Modem datasheet sleep ≈ 10 mW. (081)
  - "66% of power savings … the one last thing TF-A does during the transition to deep sleep." https://xnux.eu/log/082.html
  - Wake sources from deep: **not stated** in these posts.
- **Our measurement matches s2idle**: ~350 mA × ~3.7 V ≈ 1.3 W (docs/device.md), same as megi's 1250 mW.
- 177 mW ≈ **~46 mA** from the battery. So this hardware's standby floor is ~45–50 mA, not the few mA of a modern phone.
  2 days *with use* like a Pixel is likely out of reach on PPP; ~2.5 days pure standby is the documented best.
- On our phone (bare-console-wifi-1): PSCI v1.1 detected in firmware (Tow-Boot's TF-A). Whether it implements
  SYSTEM_SUSPEND correctly for rk3399: **unverified** until we try `deep`.
  Wake-capable devices listed in /sys/class/wakeup: tcpm (USB-C), rk808-rtc, rk818-usb, rk818-battery, gpio-keys,
  mmc0-2, serial0-0, 0-001c, alarmtimer. Modem ring/SMS line: **not identified yet**.
- CPU idle while awake is already good: both clusters spend ~99% of idle time in `cluster-sleep` (cpuidle stats).

## Deep sleep tests on our phone (bare-console-wifi-1, 2026-12-13, battery ~99%, no cable, no SIM)
Method: `echo deep > /sys/power/mem_sleep` (until reboot) + `rtcwake -m mem -s N` (RTC wake), run by David with sudo.
Read afterwards: `/sys/power/suspend_stats`, kernel log `PM: suspend entry/exit`, `rk818-bat: suspend/resume` lines (cap = gauge mAh).

| Test | Result | Gauge | Avg current |
|---|---|---|---|
| 60 s deep | ✅ entered `deep`, PSCI killed CPU1-5, RTC woke at 60 s, Wi-Fi back in ~4 s | 2706 → 2704 mAh | too coarse |
| 15 min deep (attempt 1, 2) | ❌ `write error`: suspend aborted by USB controller | — | — |
| 15 min deep (USB gadget detached) | ✅ 20:39:51 → 20:54:52, dt=901 s | 2668 → 2646 = 22 mAh | **≈ 88 mA** (±5%, gauge 1 mAh steps) |
| 8.5 h deep, overnight (modem on, USB gadget detached, power button wake) | ✅ 21:04:55 → 05:32:42, dt=30466 s, 1 suspend, no early wake | 2572 → 1908 = 664 mAh | **≈ 78 mA** → ~35 h from full |
| 15 min deep, **modem off** (`systemctl stop eg25-manager`, modem gone from lsusb) | ✅ 05:38:14 → 05:53:16, dt=899 s (1st try woke after 10 s: charger plugged in) | 1938 → 1924 = 14 mAh | **≈ 56 mA** (±7%) → ~48 h from full |
| 15 min **s2idle** (by mistake: reboot reset mem_sleep), modem on, Wi-Fi off | ✅ 06:00:35 → 06:15:36, dt=900 s | 1896 → 1816 = 80 mAh | ≈ 320 mA (s2idle is bad even with Wi-Fi off) |
| 15 min deep, modem on, **Wi-Fi off** (`nmcli r wifi off`) | ✅ 06:25:52 → 06:40:54, dt=901 s | 1728 → 1706 = 22 mAh | **≈ 88 mA**, same as Wi-Fi on → Wi-Fi costs ~0 in deep |

- **88 mA deep ≈ 33 h standby** (2916 mAh). 4× better than s2idle (~350 mA), ~2× megi's 46 mA.
  Suspects for the gap (unverified): modem not in its own sleep (eg25-manager keeps it powered; adb state unknown), Wi-Fi chip.
  Whether the rk818 gauge truly counts during deep sleep or partly estimates: **unverified**.
- **Bug: USB controller blocks suspend after a cable unplug.** At unplug: `dwc3 fe800000.usb: failed to enable ep0out`;
  every later suspend fails: `dwc3_plat_suspend returns -11` → `PM: Some devices failed to suspend`.
  Workaround: detach the USB gadget first: `echo "" > /sys/kernel/config/usb_gadget/g1/UDC`
  (re-attach: `echo fe800000.usb > …/UDC`). Gadget `g1` = USB networking, set up by the initramfs.
- After every resume: ~25× `brcmfmac: brcmf_set_channel: set chanspec … fail, reason -52` while scanning.
  Guess: no Wi-Fi country set (unverified). Wi-Fi reconnects fine.
- Awake right after resume, SSH open: ~560 mA.
- Wake sources verified: **RTC ✅**, **power button ✅** (rtcwake 300 s, pressed → woke at dt=55 s; logind `HandlePowerKey=ignore`, so the press only wakes). Modem (needs SIM), Wi-Fi: not yet.

### Overnight deep test (2026-12-13 → 14)
- Before: 96%, 4008 mV, cap 2582 (`docs/baselines/deep-12h-before.txt`). After: 84% shown, but gauge recomputed rsoc=72%, cap 1908, 3834 mV under load, rest voltage 3986 mV.
- 664 mAh in 8.46 h ≈ **78 mA**. That's 4.5× better than s2idle (~350 mA) but still ~1.7× megi's ~46 mA.
- The shown % (dsoc) lags the real charge (rsoc) after a long suspend: 84 vs 72. It's the same gauge-jump issue as with s2idle, so trust rsoc/cap.
- Gap suspects (next): modem on (eg25-manager), Wi-Fi.

### Modem off (2026-12-14)
- 15 min deep with eg25-manager stopped: **≈ 56 mA**, vs 88 mA (15 min) / 78 mA (8.5 h) with the modem on. Modem idle costs ≈ 20–30 mA.
- Remaining gap vs megi's ~46 mA: ≈ 10 mA (±7% gauge resolution). Next suspect: Wi-Fi.
- Plugging in a charger wakes the phone from deep (seen 05:37, woke after 10 s).
- For calls/SMS the modem must stay on, so its sleep cost matters (megi's modem power-saving work, unverified for our setup).
- Gotcha: `deep` is not persistent. After every reboot `/sys/power/mem_sleep` is back to s2idle (Nura cmdline); write `deep` before each test until our image sets it.

### Wi-Fi off (2026-12-14)
- Deep, modem on, Wi-Fi radio off: ≈ 88 mA, identical to Wi-Fi on (88 mA). Wi-Fi (connected, idle) costs nothing measurable in deep sleep.
- So the modem is the main cost (≈ 30 mA). The remaining ~10 mA vs megi (56 vs 46) is elsewhere or within method differences (megi measured power at the battery, we use the gauge). Unverified.
- Test command (one line, survives SSH drop): `sudo systemd-run sh -c 'echo deep>/sys/power/mem_sleep;nmcli r wifi off;sleep 3;echo>/sys/kernel/config/usb_gadget/g1/UDC;rtcwake -m mem -s 900;nmcli r wifi on'`

## Status (paused 2026-12-14)
Deep sleep works and is measured: **≈ 78–88 mA modem on, ≈ 56 mA modem off, Wi-Fi ≈ 0**. Paused until the SIM arrives.

## Software checklist (open)
1. Deep as default (kernel cmdline in our image); today manual and lost on reboot.
2. Auto-suspend when idle; nothing does it today (awake ≈ 300+ mA). Later the shell's job.
3. dwc3 USB bug blocks suspend after unplug; real fix (today: detach gadget).
4. Gauge % wrong after long sleep (dsoc lags rsoc), so sudden shutdowns.
5. Calls/SMS wake via modem RI line; untested (needs SIM).
6. **Network wake for notifications**: incoming traffic does not wake deep today. Options: Wi-Fi WoWLAN (unverified on BCM4345) or batched RTC wake-ups.
7. Wake-up discipline: batch periodic work, one shared push connection (F-Phone design rule).
8. Modem sleep settings (USB autosuspend, EG25 sleep mode): the ≈ 30 mA lever.
9. Awake drain: CPU governor, runtime PM, trim services (inventory).
10. Phase 4a logger: suspend/resume + awake sampling, no self-caused wake-ups.
