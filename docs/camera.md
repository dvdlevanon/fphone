# Camera (play/cam, throwaway experiment)

Status 2026-12-15: **paused** (David moved on; Pixel test postponed). Code in `play/cam/`; raw test material in `camera-raw/` (gitignored: shows David's face).

## How cameras work generically (research, 2026-12-14)
No per-phone-model kernel code. Four layers:
1. **Kernel driver per sensor chip** (`drivers/media/i2c/ov8858.c`, `imx258.c`) + one ISP driver per SoC (`rkisp1`).
2. **Device tree per board**: which sensor on which bus, rotation, front/back, focus motor, flash LED.
   Ours: rear `sony,imx258-pdaf` (camera@1a, rotation 270, back, dw9714 focus, flash-leds); front `ovti,ov8858` (camera@36).
3. **Userspace engine + per-sensor tuning data**: libcamera yaml (`/usr/share/libcamera/ipa/rkisp1/<sensor>.yaml`);
   Android: vendor HAL + binary tuning (Qualcomm `com.qti.tuned.<sensor>.bin`, made with licensed Chromatix).
4. **Per-unit factory calibration** (OTP/EEPROM). libcamera can fit tuning from a ColorChecker chart (`utils/tuning/rkisp1.py`).
Upstream PinePhone Pro tuning files (2023) have LSC only (from the Rockchip Android BSP): no black level, colour matrix, gamma, denoise.

## What we tried, and the blind results (David judges blind, never Claude)
- Own V4L2 pipeline, libcamera ISP output (stock): poor, dark.
- **Raw test** (single 33 ms raw frame processed on the PC, recipe #42): rated "good" next to the Pixel → the hardware is usable; the software was the problem. Recipe: `camera-raw/PROMPT-for-camera-app-session.md`.
- libcamera ISP + **our tuning files** (`play/cam/tuning/rkisp1/{ov8858,imx258}.yaml`: + BLC, CCM, gamma, denoise, sharpen): better than stock, but **recipe #42 won** the blind test (`play/cam/compare/generic/gallery.html`, key: 44 recipe; 17/33/43 ours EV 0/0.5/1; 71/22 stock EV 0/1). The ISP has no tone mapping like the recipe's.
- Decision: keep the CPU recipe, made **generic** (no sensor constants in code).
- David on `cam app` (2026-12-14): "much better than our dark starting point, much worse than my Pixel".

## Current app: `sudo ./cam app` (on the phone, from ~)
- Live view `livegrab` (recipe per frame on raw, own auto exposure), photo `rawgrab` (full-res raw) + `develop` (full recipe, 1600 px wide JPEG in /tmp/photo-N.jpg).
- Buttons: shutter, flash (off/torch/flash), front/rear, X discards the photo.
- Sensor data from the tuning yaml (`play/cam/lcgrab/tuning.h`, file found by libcamera's sensor model): black level, LSC (set nearest 5000 K), CCM. CFA order, sizes, gain range, rotation, facing from libcamera. `TUNING=<dir>` overrides the tuning folder.
- Numbers: front live ~60 ms/frame (~16 fps), rear ~90 ms (~11 fps, raw mode 2104x1560); develop front 2.8 s, rear (13 MP) 4.0 s.
- Regression: generic `develop` vs #42 on the same raw: JPEG-vs-JPEG mean diff 0.0012.
- Build on the phone (needs g++, libcamera-dev, pkgconf):
  `g++ -O3 -mcpu=cortex-a72.cortex-a53 -std=c++17 -pthread livegrab.cpp -o livegrab $(pkg-config --cflags --libs libcamera)`;
  rawgrab same flags (-O2); `g++ -O2 -std=c++17 -pthread develop.cpp -o develop`. Go app: `CGO_ENABLED=0 GOARCH=arm64 go build -o cam .`
  Copy `play/cam/tuning/` to `~/tuning/` on the phone.
- Other helpers: `lcgrab` (libcamera ISP viewfinder + full-res still on stdin "s"; still stream must be listed first to get full size), `tools/blind-generic.sh <ip>` (blind set ISP vs recipe).

## Process (how we test)
- Blind sets only: `tools/blind-generic.sh <ip>` captures, scales to 1600x1200, numbers files randomly into
  `play/cam/compare/<set>/` (gitignored), key written to a file David doesn't open (`KEY=<path>`). Gallery = copy of
  `camera-raw/gallery.html` (keys 1/2/3/x/0, click = full screen). David ranks; Claude only checks validity
  (orientation, nothing moved in the scene), never quality. Redo a set if people/hands moved.
- Phone on a stand, same scene/light for every image in a set; backlight up before judging on the phone.
- Regression check for recipe changes: develop the same raw (`camera-raw/pinephone-raw/scene/02-33000us-g1.00-3.raw`)
  and compare to the #42 JPEG (mean diff must stay ~0.001).
- Phone used: our image on SD (boot holding Volume Down), `ssh user@192.168.1.133`; tools + `tuning/` in `~`;
  DRM apps run as `sudo ./cam ...` on the phone only.

## Verified facts (libcamera v0.7.1, rkisp1)
- Raw buffers: 16-bit big-endian words, value = word>>6 (10-bit). Front OV8858 BGGR 3264x2448 (binned 1632x1224),
  rotation 90, front. Rear IMX258 RGGB 4208x3120 (live 2104x1560), rotation 270, back, max analogue gain 16.
- Screen turn = (360 − libcamera Rotation) % 360; mirror preview when Location == front.
- Tuning yaml: looked up in `$LIBCAMERA_IPA_CONFIG_PATH/rkisp1/<model>.yaml`, then /etc, then /usr/share.
  BLC values in 16-bit units (default 4096 = 64 at 10-bit); Ccm = `ccms: - ct, ccm[9], offsets[3]`; gamma via
  GammaOutCorrection. No upstream rkisp1 file has CCM or gamma.
- Two streams {StillCapture, Viewfinder}: the first gets the main path (full size); viewfinder first caps stills ~1600x1200.
- `ov8858_calib.h` is no longer used (data now in the yaml).

## Known weaknesses
- Rear: no colour matrix yet (needs calibration raws); black level = libcamera default 64 (checked on raw, OK).
- Black level no longer gain-dependent (front measured 16.2 @ g1 … 21 @ g16): costs some quality in the dark.
- Front live auto exposure / brightness hunt (exposure jumps 4–30 ms in David's log).
- Single frame only (the Pixel merges many). Screen backlight must be up (`echo 51 | sudo tee /sys/class/backlight/*/brightness`) to judge.

## Next: how much is hardware vs software? (planned, needs the Pixel)
2x2 blind test, same scene, same light, both phones side by side (one dim, one bright scene):
| | our recipe | best processing |
|---|---|---|
| PinePhone raw | A (now) | B (best offline: multi-frame stack, strong denoise) |
| Pixel single-frame raw | C | D (Pixel's own JPEG) |
A vs C = pure hardware gap; C vs D = what Google's software adds; A vs B = our software headroom.
Pixel raw: **Open Camera** (RAW = "JPEG and DNG", true single frame); Google Camera's DNG is probably already
multi-frame merged (**unverified**). Transfer: adb (USB debugging; lets Claude trigger both phones at once) or
David shoots + copies files (scene must stay still). Postponed by David (2026-12-15).
