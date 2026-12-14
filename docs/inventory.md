# Inventory: what runs on the phone

Open in a browser: `docs/inventory/<image>.html` (single file, offline). Current: `docs/inventory/bare-console-wifi-1.html`.

- `make inventory [IMAGE=name] [PHONE=user@ip]`: snapshot over SSH (`tools/phone-inventory.sh`, read-only, ~80 s)
  → `docs/inventory/<image>.tsv`, then builds the HTML (`tools/inventory-report.py` + template `tools/inventory-report.html`).
- `make report`: rebuild the HTML after editing `docs/inventory/notes.json` (what / verdict / why per unit, process,
  kernel thread group, module; plus the Findings list). Verdicts are Claude's judgement: keep / later / review / remove / kernel.
- Package → layer: our `pkgs/` = F-Phone; Nura's kernel; `systemd*` = systemd; pmaports `extra-repos/systemd` =
  Nura (systemd rebuild); other pmaports = Nura; everything else = Alpine. File → package from the image's apk db
  (`pine/work/chroot_rootfs_*`), so the build folder must match the flashed image.

## bare-console-wifi-1 (2026-12-13), headline
191 processes = 152 kernel threads + 39 user-space; 17 running services; 430 packages (358 Alpine, 39 Nura,
20 Nura systemd rebuilds, 10 systemd, 1 kernel, 2 ours); 94 kernel modules. See Findings in the report.
