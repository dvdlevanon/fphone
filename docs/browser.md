# Browser (research + first test)

Status 2026-12-15. Goal: a phone must browse the web; we use an existing engine, not our own.

## Engine choice
- **Chromium (Blink)**: chosen first. Best site compatibility; Android's Chrome and WebView prove it runs on phones.
  Android Chrome does not use CEF: it is built on Chromium's internal "content" layer with its own Android display code.
- CEF (Chromium Embedded Framework, used by Steam/Spotify): quick way to put Chromium inside another program
  (off-screen mode = pixels per frame via callback), but an extra copy per frame, desktop-tuned, everything around
  it is ours. David: "the fast way to fail", like other mobile Linuxes shipping half-working products.
- Preferred integration: **Chromium's own Wayland support** (mainstream, maintained) talking to `fphone-shell`,
  which then must speak a small Wayland subset (also needed for any other Linux app). Mobile browser UI is the open gap.
- **Ladybird**: long-term bet (independent engine, BSD, clean). First alpha 2026-11-23 (Linux x86-64 + arm64
  Flatpak/apt/rpm); beta 2027, stable 2028 (their roadmap). Mobile not their focus, no one on it: an F-Phone
  frontend (`WebView::ViewImplementation`) would help both projects. Not yet tried on the phone.
- Firefox (Gecko): Linux only as a desktop app under a compositor; embedding (GeckoView) is Android-only. Skipped.
- Plan: keep the engine swappable (shell shows frames + forwards input).

## Test 1: stock Chromium in `cage` (best case, no code of ours) ✅ works
`cage` = tiny Wayland kiosk compositor (wlroots): one app, full screen. Measuring tool only, not part of F-Phone.
- Packages (Nura v26.06, all present): `sudo apk add cage chromium seatd font-noto wlr-randr grim`
  (chromium 158, cage 0.3.0; +612 MB disk).
- Run (from SSH): David starts `sudo seatd -g video` (no service shipped); then as user:
  `systemd-run --user --unit=webtest -E LIBSEAT_BACKEND=seatd cage -- ~/web.sh [url]`, where `~/web.sh` is
  `wlr-randr --output DSI-1 --scale 2; exec chromium --ozone-platform=wayland --touch-events=enabled --no-first-run --remote-debugging-port=9222 "$url"`.
  Stop: `systemctl --user stop webtest`. Screenshot of the real panel: `WAYLAND_DISPLAY=wayland-0 grim out.png`.
- GPU: wlroots on Panfrost (Mali-T860 MC4, GLES 3.1, Mesa 26.1.6). VA-API init fails (no hardware video decode path).
- Gotchas:
  - Starting cage from a plain `ssh ... &` died after ~8 s → run it as a user systemd unit.
  - First try showed a black screen (panel asleep before cage started); after a reboot it worked.
    `/sys/class/graphics/fb0/blank` reads 4 even while the console is visible: not a usable signal.
  - `--force-device-scale-factor=2` with output scale 1 → quarter screen, blurry, flicker. Fix: output scale 2
    via `wlr-randr` inside cage, no forced factor. Then full screen, sharp, mobile layout.
- Numbers (Wikipedia article open, idle): RAM used 509 MB total (190 MB before Chromium → ~320 MB), CPU 98% idle,
  temperature ~43 °C.
- David (2026-12-15): "it works, its working fine, not bad at all" (scroll, tap).

## Next
- Heavier sites: news, YouTube (video, expect software decode), Gmail; page load times; RAM with 3 tabs.
- On-screen keyboard: none in this setup (address bar needs one).
- Same test with Ladybird (arm64 Flatpak) for comparison.
