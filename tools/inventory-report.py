#!/usr/bin/env python3
"""Build a single-page HTML inventory report from tools/phone-inventory.sh output.

Usage: tools/inventory-report.py docs/inventory/<image>.tsv [-o docs/inventory/<image>.html]

Inputs (all local, read-only):
  - the .tsv snapshot from the phone
  - docs/inventory/notes.json (annotations: what / verdict / why)
  - pine/work/chroot_rootfs_*/lib/apk/db/installed (file -> package map of the same image)
  - pine/work/cache_git/pmaports (which packages are Nura's)
  - pkgs/ (which packages are ours)
"""
import argparse, collections, html, json, os, re, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PMAPORTS = ROOT / "pine/work/cache_git/pmaports"
ROOTFS = ROOT / "pine/work/chroot_rootfs_pine64-pinephonepro"


def read_sections(path):
    sec, cur = collections.defaultdict(list), None
    for line in open(path, encoding="utf-8", errors="replace"):
        line = line.rstrip("\n")
        if line.startswith("#") and line[1:].isupper():
            cur = line[1:]
            continue
        if cur and line:
            sec[cur].append(line.split("\t"))
    return sec


def file_owners():
    """path (no leading /) -> package, from the image's apk database."""
    owners, pkg, d = {}, None, ""
    db = ROOTFS / "lib/apk/db/installed"
    if not db.exists():
        return owners
    for line in open(db, encoding="utf-8", errors="replace"):
        line = line.rstrip("\n")
        if line.startswith("P:"):
            pkg = line[2:]
        elif line.startswith("F:"):
            d = line[2:]
        elif line.startswith("R:") and pkg:
            owners[f"{d}/{line[2:]}" if d else line[2:]] = pkg
    return owners


BIN_DIRS = ("bin/", "sbin/", "usr/bin/", "usr/sbin/")


def owner_of(path, owners):
    if not path or not path.startswith("/"):
        return ""
    p = path.lstrip("/")
    cands = [p]
    # usr-merge: /bin, /sbin, /usr/sbin are links into /usr/bin; the apk db may record any of them
    for a in BIN_DIRS:
        if p.startswith(a):
            cands += [b + p[len(a):] for b in BIN_DIRS]
    if p.startswith("lib/"):
        cands.append("usr/" + p)
    if p.startswith("usr/lib/"):
        cands.append(p[4:])
    for c in cands:
        if c in owners:
            return owners[c]
    return ""


def owner_by_name(name, owners):
    """Program name without a path (argv0 like 'tee' or 'sshd-session.pam: user'): look it up in bin dirs."""
    name = name.split(":")[0].split()[0].lstrip("-") if name else ""
    if not name:
        return ""
    for b in BIN_DIRS:
        if b + name in owners:
            return owners[b + name]
    hits = {pkg for path, pkg in owners.items() if path.rsplit("/", 1)[-1] == name}
    if len(hits) == 1:
        return hits.pop()
    if name in ("ash", "sh", "init", "tee"):
        return "busybox"   # BusyBox applets: no file of their own in the apk db
    return ""


def origin_sets():
    nura, systemd_rebuild = set(), set()
    for apk in PMAPORTS.rglob("APKBUILD"):
        if ".git" in apk.parts:
            continue
        name = apk.parent.name
        if "extra-repos" in apk.parts:
            systemd_rebuild.add(name)
        else:
            nura.add(name)
    ours = {p.name for p in (ROOT / "pkgs").iterdir() if p.is_dir()}
    return nura, systemd_rebuild, ours


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("tsv")
    ap.add_argument("-o", "--out")
    a = ap.parse_args()
    tsv = Path(a.tsv)
    out = Path(a.out) if a.out else tsv.with_suffix(".html")
    image = tsv.stem

    sec = read_sections(tsv)
    notes = json.load(open(ROOT / "docs/inventory/notes.json"))
    owners = file_owners()
    nura, sysrb, ours = origin_sets()
    meta = {r[0]: r[1] for r in sec["META"] if len(r) > 1}
    users = {r[0]: r[1] for r in sec["USERS"] if len(r) > 1}
    tck = int(meta.get("clk_tck", "100") or 100)

    # ---- packages
    pkgs = {}
    for r in sec["PKGS"]:
        r += [""] * (6 - len(r))
        name, ver, origin, size, desc = r[0], r[1], r[2] or r[0], r[3], r[4]
        pkgs[name] = {"name": name, "version": ver, "origin": origin, "size": int(size or 0), "desc": desc}
    world = {r[0] for r in sec["WORLD"] if r and r[0]}

    def layer_of_pkg(name):
        if not name:
            return "unknown"
        p = pkgs.get(name, {"origin": name})
        o = p["origin"]
        if name in ours or o in ours:
            return "F-Phone"
        if o.startswith("linux-") and o in nura:
            return "kernel"
        if o in ("systemd", "systemd-services") or name.startswith("systemd"):
            return "systemd"
        if o in sysrb:
            return "Nura (systemd rebuild)"
        if o in nura:
            return "Nura"
        return "Alpine"

    for p in pkgs.values():
        p["layer"] = layer_of_pkg(p["name"])
        p["explicit"] = p["name"] in world

    # ---- units
    execs = {r[0]: r[1] for r in sec["EXEC"] if len(r) > 1}
    unit_notes, patterns = notes.get("units", {}), notes.get("unit_patterns", [])

    def note_for_unit(u):
        if u in unit_notes:
            return unit_notes[u]
        for pat in patterns:
            if re.search(pat["match"], u):
                return {**pat, "generic": True}
        return {}

    units = []
    for r in sec["UNITS"]:
        r += [""] * (7 - len(r))
        u, load, active, sub, en, frag, desc = r[:7]
        ex = execs.get(u, "")
        pkg = owner_of(ex, owners) or owner_of(frag, owners)
        n = note_for_unit(u)
        units.append({"unit": u, "type": u.rsplit(".", 1)[-1], "load": load, "active": active, "sub": sub,
                      "enabled": en, "fragment": frag, "exec": ex, "desc": desc, "package": pkg,
                      "layer": "unknown" if load == "not-found"
                      else "systemd" if (pkg.startswith("systemd") or (not pkg and (u.startswith("systemd-")
                                         or u.rsplit(".", 1)[-1] in ("mount", "swap", "target"))))
                      else layer_of_pkg(pkg),
                      "what": n.get("what", ""), "verdict": n.get("verdict", ""), "why": n.get("why", ""),
                      "generic_note": bool(n.get("generic"))})
    unit_by_name = {u["unit"]: u for u in units}

    # ---- processes
    kt_notes, proc_notes = notes.get("kthreads", {}), notes.get("procs", {})

    def kgroup(comm):
        g = re.split(r"[/:]", comm)[0]
        g = re.sub(r"-?\d+$", "", g)
        return g

    procs = []
    for r in sec["PROC"]:
        r += [""] * (12 - len(r))
        pid, ppid, uid, comm, state, thr, rss, ticks, kt, unit, argv0, cmd = r[:12]
        kt = kt == "1"
        pkg, layer, n = "", "", {}
        if kt:
            layer = "kernel"
            g = kgroup(comm)
            n = kt_notes.get(g, {"what": "Kernel thread.", "verdict": "kernel"})
        else:
            pkg = owner_of(argv0, owners) or (owner_by_name(argv0, owners) if not argv0.startswith("/") else "")
            if not pkg and unit in execs:
                pkg = owner_of(execs[unit], owners)
            if unit == "init.scope" and pid != "1" and comm in ("init", "tee", "logger", "unudhcpd"):
                layer = "Nura initramfs"
            elif pkg.startswith("systemd") or comm.startswith("systemd") or comm == "(sd-pam)":
                layer = "systemd"
                pkg = pkg or "systemd"
            else:
                layer = layer_of_pkg(pkg)
            un = unit_by_name.get(unit, {})
            n = proc_notes.get(comm) or ({"what": un.get("what"), "verdict": un.get("verdict"), "why": un.get("why")}
                                         if un.get("what") else {})
        procs.append({"pid": int(pid), "ppid": int(ppid or 0), "user": users.get(uid, uid), "comm": comm,
                      "state": state, "threads": int(thr or 0), "rss_kb": int(rss or 0),
                      "cpu_s": round(int(ticks or 0) / tck, 2), "kthread": kt, "unit": unit, "cmd": cmd.strip(),
                      "package": pkg, "layer": layer, "group": kgroup(comm) if kt else "",
                      "what": n.get("what", "") or "", "verdict": n.get("verdict", "") or "", "why": n.get("why", "") or ""})

    # ---- modules
    mod_notes = notes.get("modules", {})
    modules = []
    for r in sec["MODULES"]:
        r += [""] * (4 - len(r))
        name, size, refs, users_ = r[:4]
        what = mod_notes.get(name, "")
        modules.append({"name": name, "size": int(size or 0), "refs": int(refs or 0),
                        "used_by": users_.strip(",-") if users_ not in ("-", "") else "",
                        "what": what, "area": what.split(":")[0] if ":" in what else ""})

    data = {"image": image, "meta": meta, "procs": procs, "units": units, "pkgs": sorted(pkgs.values(), key=lambda p: -p["size"]),
            "modules": modules, "findings": notes.get("findings", []), "about": notes.get("_about", "")}

    tpl = (ROOT / "tools/inventory-report.html").read_text()
    page = tpl.replace("/*__DATA__*/null", json.dumps(data, ensure_ascii=False).replace("</", "<\\/")) \
              .replace("__TITLE__", html.escape(f"F-Phone inventory: {image}"))
    out.write_text(page)
    print(f"wrote {out} ({len(procs)} processes, {len(units)} units, {len(pkgs)} packages, {len(modules)} modules)")


if __name__ == "__main__":
    sys.exit(main())
