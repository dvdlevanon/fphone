# F-Phone dev Makefile. Everything stays under this repo (pine/).
# Run as your normal user: pmbootstrap calls sudo itself when it needs root.
# This Makefile never writes to a block device (no --disk, no dd).

PMB    := tools/pmb
OUT    := pine/out
FPHONE_PKGS := $(notdir $(wildcard pkgs/*))
PHONE  ?= user@192.168.1.157
# Image name for reports, e.g. make inventory IMAGE=bare-console-wifi-2
IMAGE  ?= bare-console-wifi-1

.PHONY: help inventory report status pkgs chroot image export shutdown log usbnet ssh

help:
	@echo "make status    - show pmbootstrap config (no root)"
	@echo "make pkgs      - copy pkgs/ into pmaports (fills Wi-Fi from secrets/wifi.env)"
	@echo "make chroot    - set up the native build chroot (sudo)"
	@echo "make image     - build the bare image: UI console, systemd, sshd on (sudo; asks for the phone user's password)"
	@echo "make export    - link built image files into $(OUT)/"
	@echo "make shutdown  - unmount chroots (sudo)"
	@echo "make log       - follow the pmbootstrap log"
	@echo "make inventory - snapshot the phone (PHONE=$(PHONE)) into docs/inventory/$$IMAGE.tsv + .html"
	@echo "make report    - rebuild the HTML from the last snapshot (after editing notes.json)"
	@echo "make usbnet    - bring up USB networking to the phone (sudo, temporary)"
	@echo "make ssh       - ssh to the phone over USB"

status:
	$(PMB) status

chroot:
	$(PMB) build_init

pkgs:
	tools/sync-pkgs.sh

# Build our packages first: pmbootstrap zaps/recreates the native chroot after building,
# which breaks a build done inside 'install' (busybox losetup, no --json). --force: always
# rebuild (a changed secret doesn't change pkgver).
image: pkgs
	$(PMB) build --force --arch aarch64 $(FPHONE_PKGS)
	$(PMB) install

export:
	mkdir -p $(OUT)
	$(PMB) export --no-install $(OUT)

shutdown:
	$(PMB) shutdown

log:
	$(PMB) log

usbnet:
	tools/usbnet.sh

ssh:
	ssh user@172.16.42.1

inventory:
	ssh $(PHONE) sh -s < tools/phone-inventory.sh > docs/inventory/$(IMAGE).tsv
	tools/inventory-report.py docs/inventory/$(IMAGE).tsv

report:
	tools/inventory-report.py docs/inventory/$(IMAGE).tsv
