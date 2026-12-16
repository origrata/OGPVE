#!/usr/bin/env python3
"""Lacak semua CVE Ubuntu 26.04 LTS (resolute) untuk OGPVE — tanpa lolos diam-diam.

Sumber resmi (feed stabil Canonical, bukan hanya API web):
  * OVAL CVE : https://security-metadata.canonical.com/oval/com.ubuntu.resolute.cve.oval.xml.bz2
               (termasuk CVE yang BELUM fixed: "might be affected and may need fixing")
  * OVAL USN : https://security-metadata.canonical.com/oval/com.ubuntu.resolute.usn.oval.xml.bz2
  * API USN  : https://ubuntu.com/security/notices.json?release=resolute  (cross-check saja;
               Canonical menyatakan API ini masih work-in-progress untuk otomasi produksi)

Mode:
  (default)        unduh/parse kedua OVAL, filter ke scope ogpve-packages.txt, tampilkan ringkasan.
  --all            tampilkan total seluruh resolute (semua paket), bukan hanya scope.
  --write-baseline FILE   tulis baseline JSON (scope) untuk dibandingkan di CI/lain hari.
  --baseline FILE         bandingkan kondisi sekarang vs baseline; exit 1 bila ada
                          record BARU/BERUBAH dalam scope (wajib review + refresh baseline).
  --manifest FILE         file TSV hasil: dpkg-query -W -f='${Package}\t${Version}\n'
                          tandai paket terpasang yang tertinggal dari versi fixed (exit 2).
  --fail-on-unfixed       exit 3 bila ada CVE unfixed (needed/needs-triage) dalam scope.
  --usn-latest N          cross-check N USN terbaru dari API vs OVAL USN; exit 4 bila ada celah.
  --cve-oval/--usn-oval   pakai file lokal (tes/offline). --cache-dir menyimpan hasil unduhan.
  --report-out FILE       tulis laporan Markdown.
  --selftest              uji perbandingan versi Debian + parser pola criterion.

Exit code: 0 bersih, 1 baseline berubah, 2 manifest tertinggal patch, 3 ada unfixed, 4 celah feed.
Bila beberapa kondisi terjadi sekaligus, kode keluar = yang paling awal dari urutan di atas
(semuanya tetap tercetak di laporan; tidak ada yang disembunyikan).
"""
from __future__ import annotations

import argparse
import bz2
import json
import re
import sys
import urllib.request
import xml.etree.ElementTree as ET
from collections import Counter, defaultdict
from datetime import datetime, timezone
from pathlib import Path

RELEASE = "resolute"  # Ubuntu 26.04 LTS
OVAL_NS = {"o": "http://oval.mitre.org/XMLSchema/oval-definitions-5"}
CVE_OVAL_URL = f"https://security-metadata.canonical.com/oval/com.ubuntu.{RELEASE}.cve.oval.xml.bz2"
USN_OVAL_URL = f"https://security-metadata.canonical.com/oval/com.ubuntu.{RELEASE}.usn.oval.xml.bz2"
USN_API_URL = f"https://ubuntu.com/security/notices.json?release={RELEASE}&limit=20&offset=0"
# Pocket: "resolute" (main/security) juga "esm-infra/resolute" & "esm-apps/resolute" (Ubuntu Pro/ESM).
# Keduanya WAJIB tertangkap — fix yang hanya ada di ESM tetap recovery path yang harus tercatat.
CRITERION_RE = re.compile(
    r"^'?([\w.+-]+)'? (?:source package in ((?:esm-infra/|esm-apps/)?resolute),|kernel in resolute) (.+)$"
)
FIXED_NOTE_RE = re.compile(r"note: '([^']+)'")


# ---------------------------------------------------------------- versi Debian
def _verrevcmp(a: str, b: str) -> int:
    """Bandingkan fragmen non-digit/digit ala dpkg (tilde mengurut sebelum segalanya)."""
    def order(ch: str | None) -> int:
        if ch is None or ch.isdigit():
            return 0
        if ch == "~":
            return -1
        if ch.isalpha():
            return ord(ch)
        return ord(ch) + 256

    i = j = 0
    while i < len(a) or j < len(b):
        first_diff = 0
        while (i < len(a) and not a[i].isdigit()) or (j < len(b) and not b[j].isdigit()):
            oa = order(a[i] if i < len(a) else None)
            ob = order(b[j] if j < len(b) else None)
            if oa != ob:
                return -1 if oa < ob else 1
            i += 1
            j += 1
        while i < len(a) and a[i] == "0":
            i += 1
        while j < len(b) and b[j] == "0":
            j += 1
        while i < len(a) and j < len(b) and a[i].isdigit() and b[j].isdigit():
            if first_diff == 0 and a[i] != b[j]:
                first_diff = -1 if a[i] < b[j] else 1
            i += 1
            j += 1
        if i < len(a) and a[i].isdigit():
            return 1
        if j < len(b) and b[j].isdigit():
            return -1
        if first_diff:
            return first_diff
    return 0


def _split_version(v: str) -> tuple[int, str, str]:
    epoch = 0
    if ":" in v:
        head, v = v.split(":", 1)
        epoch = int(head) if head.isdigit() else 0
    upstream, sep, revision = v.rpartition("-")
    if not sep:
        upstream, revision = v, "0"
    return epoch, upstream, revision


def deb_cmp(a: str, b: str) -> int:
    """-1 bila a<b, 0 bila sama, 1 bila a>b (algoritma dpkg --compare-versions)."""
    ea, ua, ra = _split_version(a)
    eb, ub, rb = _split_version(b)
    if ea != eb:
        return -1 if ea < eb else 1
    c = _verrevcmp(ua, ub)
    return c if c else _verrevcmp(ra, rb)


# ------------------------------------------------------------------- parsing
def load_scope(path: Path) -> dict[str, list[str]]:
    scope: dict[str, list[str]] = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.split("#", 1)[0].strip()
        if not line:
            continue
        src, _, bins = line.partition("|")
        src = src.strip()
        scope[src] = [b.strip() for b in bins.split(",") if b.strip()]
    return scope


def criterion_status(rest: str) -> tuple[str, str]:
    """Petakan teks criterion OVAL -> (status, fixed_version). Tak dikenal = unknown (jangan dibuang)."""
    m = FIXED_NOTE_RE.search(rest)
    fixed = m.group(1) if m else ""
    if "has been fixed" in rest:
        return "fixed", fixed
    if "might be affected and may need fixing" in rest:
        return "unfixed", ""
    if "not affected" in rest or "does not exist" in rest:
        return "not-affected", ""
    return "unknown", fixed


def fetch(path_or_url: str, cache_dir: Path | None, name: str) -> Path:
    p = Path(path_or_url)
    if p.exists():
        return p
    cache_dir.mkdir(parents=True, exist_ok=True)
    dst = cache_dir / name
    if not dst.exists():
        print(f"[unduh] {path_or_url}", file=sys.stderr)
        urllib.request.urlretrieve(path_or_url, dst)
    return dst


def parse_oval(path: Path, kind: str) -> tuple[list[dict], str]:
    """kind='cve' atau 'usn'. Mengembalikan (records, generator_timestamp)."""
    opener = bz2.open if path.suffix == ".bz2" else open
    with opener(path, "rb") as fh:
        root = ET.parse(fh).getroot()
    ts_el = root.find(".//{http://oval.mitre.org/XMLSchema/oval-common-5}timestamp")
    generated = ts_el.text if ts_el is not None else ""
    defs = root.find("o:definitions", OVAL_NS)
    id_re = re.compile(r"^((?:CVE|USN)-\d{4}-\d+)", re.IGNORECASE)
    records: list[dict] = []
    if defs is None:
        return records, generated
    want_class = "vulnerability" if kind == "cve" else "patch"  # USN OVAL memakai class="patch"
    for d in defs.findall("o:definition", OVAL_NS):
        if d.get("class") != want_class:
            continue
        md = d.find("o:metadata", OVAL_NS)
        if md is None:
            continue
        title = md.findtext("o:title", default="", namespaces=OVAL_NS) or ""
        m = id_re.match(title)
        if not m:
            continue
        rec_id = m.group(1).upper()
        severity = (md.findtext("o:advisory/o:severity", default="", namespaces=OVAL_NS) or "").strip().lower()
        usn_refs = [r.get("ref_id") for r in md.findall("o:reference", OVAL_NS) if r.get("source") == "USN"]
        cve_refs = [r.get("ref_id") for r in md.findall("o:reference", OVAL_NS) if r.get("source") == "CVE"]
        for crit in d.findall(".//o:criterion", OVAL_NS):
            comment = crit.get("comment") or ""
            cm = CRITERION_RE.match(comment)
            if not cm:
                continue
            pkg, pocket, rest = cm.group(1), (cm.group(2) or "resolute"), cm.group(3)
            status, fixed = criterion_status(rest)
            records.append({
                "id": rec_id, "kind": kind, "package": pkg, "pocket": pocket, "status": status,
                "fixed_version": fixed, "severity": severity,
                "usns": usn_refs if kind == "cve" else [rec_id],
                "cves": cve_refs if kind == "usn" else [rec_id],
                "criterion": rest,
            })
    return records, generated


def parse_usn_oval(path: Path) -> tuple[list[dict], str]:
    return parse_oval(path, "usn")


def usn_api_latest(limit: int = 20) -> list[str]:
    url = f"https://ubuntu.com/security/notices.json?release={RELEASE}&limit={limit}&offset=0"
    with urllib.request.urlopen(url, timeout=60) as r:
        data = json.load(r)
    return [n["id"] for n in data.get("notices", [])]


# ------------------------------------------------------------------- laporan
def summarize(cve_recs: list[dict], usn_recs: list[dict], scope: dict[str, list[str]]) -> dict:
    def scoped(recs: list[dict]) -> list[dict]:
        return [r for r in recs if r["package"] in scope]

    cve_s, usn_s = scoped(cve_recs), scoped(usn_recs)
    per_pkg: dict[str, dict] = {}
    for pkg in sorted(scope):
        recs = [r for r in cve_s if r["package"] == pkg]
        unfixed = [r for r in recs if r["status"] in ("unfixed", "unknown")]
        per_pkg[pkg] = {
            "cve_records": len(recs),
            "fixed": sum(1 for r in recs if r["status"] == "fixed"),
            "unfixed": len(unfixed),
            "unfixed_high_critical": [r["id"] for r in unfixed if r["severity"] in ("high", "critical")],
            "unfixed_list": [{"id": r["id"], "severity": r["severity"], "usns": r["usns"]} for r in unfixed],
            "usn_records": sum(1 for r in usn_s if r["package"] == pkg),
            "latest_usns": sorted({r["id"] for r in usn_s if r["package"] == pkg}, reverse=True)[:3],
        }
    return {
        "release": RELEASE,
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "all_resolute": {
            "cve_records": len(cve_recs),
            "unique_cves": len({r["id"] for r in cve_recs}),
            "unique_source_packages_cve": len({r["package"] for r in cve_recs}),
            "usn_records": len(usn_recs),
            "unique_usns": len({r["id"] for r in usn_recs}),
        },
        "scope": {
            "packages": sorted(scope),
            "cve_records": len(cve_s),
            "unique_cves": len({r["id"] for r in cve_s}),
            "fixed": sum(1 for r in cve_s if r["status"] == "fixed"),
            "unfixed_or_unknown": sum(1 for r in cve_s if r["status"] in ("unfixed", "unknown")),
            "usn_records": len(usn_s),
            "unique_usns": len({r["id"] for r in usn_s}),
            "per_package": per_pkg,
        },
    }


def baseline_of(summary: dict, cve_recs: list[dict], usn_recs: list[dict], scope: dict) -> dict:
    key = lambda r: (r["id"], r["package"])  # noqa: E731
    def flat(recs, fields):
        return {f"{r['id']}|{r['package']}": {f: r[f] for f in fields}
                for r in sorted((x for x in recs if x["package"] in scope), key=key)}
    return {
        "release": RELEASE,
        "note": "Baseline scope OGPVE. Perubahan vs baseline = wajib review manusia sebelum commit ulang.",
        "summary": summary,
        "cve": flat(cve_recs, ("status", "fixed_version", "severity", "pocket")),
        "usn": flat(usn_recs, ("status", "fixed_version", "pocket")),
    }


def diff_baseline(old: dict, new: dict) -> list[str]:
    diffs: list[str] = []
    for section in ("cve", "usn"):
        o, n = old.get(section, {}), new.get(section, {})
        for k in sorted(set(o) | set(n)):
            if k not in o:
                diffs.append(f"BARU    [{section}] {k} -> {n[k]}")
            elif k not in n:
                diffs.append(f"HILANG  [{section}] {k} (pernah ada di baseline, sekarang tidak di feed)")
            elif o[k] != n[k]:
                diffs.append(f"BERUBAH [{section}] {k}: {o[k]} -> {n[k]}")
    return diffs


def check_manifest(manifest: Path, cve_recs: list[dict], scope: dict[str, list[str]]) -> list[str]:
    bin2src: dict[str, list[str]] = defaultdict(list)
    for src, bins in scope.items():
        for b in [src, *bins]:
            if src not in bin2src[b]:
                bin2src[b].append(src)
    fixed_by_pkg: dict[str, list[dict]] = defaultdict(list)
    unfixed_by_pkg: dict[str, list[dict]] = defaultdict(list)
    for r in cve_recs:
        if r["status"] == "fixed" and r["fixed_version"]:
            fixed_by_pkg[r["package"]].append(r)
        elif r["status"] in ("unfixed", "unknown"):
            unfixed_by_pkg[r["package"]].append(r)
    problems: list[str] = []
    for line in manifest.read_text(encoding="utf-8").splitlines():
        parts = line.strip().split()
        if len(parts) < 2:
            continue
        binary = re.sub(r":\w+$", "", parts[0])  # buang suffix arsitektur :amd64
        version = parts[1]
        for src in bin2src.get(binary, []):
            behind = [r for r in fixed_by_pkg.get(src, []) if deb_cmp(version, r["fixed_version"]) < 0]
            if behind:
                worst = max(behind, key=lambda r: r["fixed_version"])
                esm = " [fix hanya di Ubuntu Pro/ESM]" if "esm" in worst["fixed_version"] else ""
                problems.append(
                    f"TERTINGGAL {binary} {version} < fixed {worst['fixed_version']} "
                    f"untuk {worst['id']} (source {src}){esm}"
                )
        # qemu & qemu-hwe berbagi binary yang sama: gabungkan baris unfixed yang identik
        # supaya laporan manifest tidak dobel; daftar CVE-nya tetap lengkap.
        unfixed_groups: dict[frozenset, list[str]] = defaultdict(list)
        for src in bin2src.get(binary, []):
            if unfixed_by_pkg.get(src):
                unfixed_groups[frozenset(r["id"] for r in unfixed_by_pkg[src])].append(src)
        for ids_set, srcs in unfixed_groups.items():
            problems.append(
                f"UNFIXED  {binary} source={'+'.join(srcs)}: {len(ids_set)} CVE belum fixed: "
                f"{','.join(sorted(ids_set))}"
            )
    return problems


def selftest() -> int:
    cases = [
        ("1.0~rc1", "1.0", -1), ("1.0", "1.0", 0), ("1.0-1", "1.0-2", -1),
        ("1:1.0", "2.0", 1), ("3.5.5-1ubuntu3.8", "3.5.5-1ubuntu3.7", 1),
        ("1.25.0-2ubuntu4.5", "1.25.0-2ubuntu4.5", 0), ("7.0.0-48.48", "7.0.0-44.44", 1),
        ("1.9.17p2-1ubuntu3.3", "1.9.17p2-1ubuntu3.2", 1), ("2025.11-3ubuntu7.3", "2025.11-3ubuntu7.2", 1),
        ("1.0~", "1.0", -1), ("1.0a", "1.0", 1),
    ]
    fails = 0
    for a, b, want in cases:
        got = deb_cmp(a, b)
        got = (got > 0) - (got < 0)
        ok = got == want
        fails += 0 if ok else 1
        print(f"{'OK ' if ok else 'GAGAL'} deb_cmp({a!r},{b!r})={got} (harap {want})")
    st, _ = criterion_status("is affected and has been fixed (note: '1.2-3').")
    print("parser fixed:", "OK" if (st, _) == ("fixed", "1.2-3") else f"GAGAL {(st,_)}")
    fails += 0 if (st, _) == ("fixed", "1.2-3") else 1
    st, _ = criterion_status("might be affected and may need fixing.")
    print("parser unfixed:", "OK" if st == "unfixed" else "GAGAL")
    fails += 0 if st == "unfixed" else 1
    return 1 if fails else 0


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--scope-file", default=str(Path(__file__).with_name("ogpve-packages.txt")))
    ap.add_argument("--cve-oval", default=CVE_OVAL_URL)
    ap.add_argument("--usn-oval", default=USN_OVAL_URL)
    ap.add_argument("--cache-dir", default="/tmp/opencode/ogpve-cve-cache")
    ap.add_argument("--all", action="store_true", help="tampilkan total semua paket resolute")
    ap.add_argument("--write-baseline", metavar="FILE")
    ap.add_argument("--baseline", metavar="FILE")
    ap.add_argument("--manifest", metavar="FILE", help="TSV dpkg-query: Package<tab>Version")
    ap.add_argument("--fail-on-unfixed", action="store_true")
    ap.add_argument("--usn-latest", type=int, default=0, metavar="N", help="cross-check N USN terbaru API vs OVAL")
    ap.add_argument("--report-out", metavar="FILE")
    ap.add_argument("--selftest", action="store_true")
    args = ap.parse_args(argv)

    if args.selftest:
        return selftest()

    scope = load_scope(Path(args.scope_file))
    cache = Path(args.cache_dir)
    cve_path = fetch(args.cve_oval, cache, f"com.ubuntu.{RELEASE}.cve.oval.xml.bz2")
    usn_path = fetch(args.usn_oval, cache, f"com.ubuntu.{RELEASE}.usn.oval.xml.bz2")
    cve_recs, cve_ts = parse_oval(cve_path, "cve")
    usn_recs, usn_ts = parse_usn_oval(usn_path)
    summary = summarize(cve_recs, usn_recs, scope)
    summary["feeds"] = {"cve_oval_generated": cve_ts, "usn_oval_generated": usn_ts,
                        "cve_oval_url": CVE_OVAL_URL, "usn_oval_url": USN_OVAL_URL}

    a = summary["all_resolute"]
    s = summary["scope"]
    print(f"Feed OVAL digenerate: CVE={cve_ts} USN={usn_ts}")
    print(f"[semua resolute] CVE records={a['cve_records']} unik={a['unique_cves']} "
          f"source-pkg={a['unique_source_packages_cve']} | USN records={a['usn_records']} unik={a['unique_usns']}")
    print(f"[scope OGPVE] {len(scope)} source pkg | CVE records={s['cve_records']} unik={s['unique_cves']} "
          f"fixed={s['fixed']} unfixed/unknown={s['unfixed_or_unknown']} | USN unik={s['unique_usns']}")
    print("\nPer paket scope (CVE):")
    for pkg, v in s["per_package"].items():
        flag = "  <-- ADA UNFIXED" if v["unfixed"] else ""
        print(f"  {pkg:16s} fixed={v['fixed']:5d} unfixed={v['unfixed']:4d} usn={v['usn_records']:3d}{flag}")
        if v["unfixed_high_critical"]:
            print(f"      high/critical unfixed: {', '.join(v['unfixed_high_critical'])}")
    zero = [p for p in scope if s["per_package"][p]["cve_records"] == 0 and s["per_package"][p]["usn_records"] == 0]
    print(f"\nPaket scope dengan 0 record di feed hari ini (tetap dilacak): {', '.join(zero) or '-'}")

    exit_code = 0
    new_baseline = baseline_of(summary, cve_recs, usn_recs, scope)

    if args.write_baseline:
        Path(args.write_baseline).parent.mkdir(parents=True, exist_ok=True)
        Path(args.write_baseline).write_text(json.dumps(new_baseline, indent=1, sort_keys=True) + "\n", encoding="utf-8")
        print(f"\n[baseline] ditulis: {args.write_baseline}")

    if args.baseline:
        old = json.loads(Path(args.baseline).read_text(encoding="utf-8"))
        diffs = diff_baseline(old, new_baseline)
        print(f"\n[baseline] perbedaan vs {args.baseline}: {len(diffs)} record")
        for dline in diffs[:200]:
            print("  " + dline)
        if len(diffs) > 200:
            print(f"  ... dan {len(diffs) - 200} lainnya (lihat --report-out / jalankan ulang dengan output penuh)")
        if diffs:
            exit_code = exit_code or 1
            print("[baseline] GAGAL: ada record baru/berubah — review manusia, lalu refresh baseline bila memang aman.")

    if args.manifest:
        problems = check_manifest(Path(args.manifest), cve_recs, scope)
        print(f"\n[manifest] {args.manifest}: {len(problems)} masalah")
        for p in problems:
            print("  " + p)
        if problems:
            exit_code = exit_code or 2

    if args.fail_on_unfixed and s["unfixed_or_unknown"]:
        print(f"\n[unfixed] GAGAL: {s['unfixed_or_unknown']} record unfixed/unknown dalam scope.")
        exit_code = exit_code or 3

    if args.usn_latest:
        latest_api = usn_api_latest(args.usn_latest)
        in_oval = {r["id"] for r in usn_recs}
        missing = [u for u in latest_api if u not in in_oval]
        print(f"\n[cross-check USN] {args.usn_latest} terbaru dari API; tidak ada di OVAL USN: {missing or '-'}")
        if missing:
            print("[cross-check] GAGAL: feed OVAL tertinggal dari API — jangan nyatakan aman sebelum sinkron.")
            exit_code = exit_code or 4

    if args.report_out:
        lines = [
            f"# Laporan CVE Ubuntu 26.04 LTS (resolute) — scope OGPVE",
            "",
            f"- Digenerate: {summary['generated_at']}",
            f"- Feed OVAL CVE: {cve_ts} | OVAL USN: {usn_ts}",
            f"- Semua resolute: {a['cve_records']} CVE records ({a['unique_cves']} unik, "
            f"{a['unique_source_packages_cve']} source pkg), {a['unique_usns']} USN unik",
            f"- Scope OGPVE: {s['cve_records']} CVE records ({s['unique_cves']} unik), fixed={s['fixed']}, "
            f"unfixed/unknown={s['unfixed_or_unknown']}, USN unik={s['unique_usns']}",
            "",
            "| Source pkg | CVE fixed | CVE unfixed | USN records | USN terbaru |",
            "|---|---:|---:|---:|---|",
        ]
        for pkg, v in s["per_package"].items():
            lines.append(f"| {pkg} | {v['fixed']} | {v['unfixed']} | {v['usn_records']} | {', '.join(v['latest_usns'])} |")
        lines += ["", "## Unfixed / unknown dalam scope", ""]
        any_unfixed = False
        for pkg, v in s["per_package"].items():
            for u in v["unfixed_list"]:
                any_unfixed = True
                lines.append(f"- **{u['id']}** ({u['severity']}) — `{pkg}` — USN terkait: {', '.join(u['usns']) or '-'}")
        if not any_unfixed:
            lines.append("- (tidak ada)")
        lines += ["", f"Paket scope 0 record hari ini (tetap dilacak): {', '.join(zero) or '-'}", ""]
        Path(args.report_out).parent.mkdir(parents=True, exist_ok=True)
        Path(args.report_out).write_text("\n".join(lines), encoding="utf-8")
        print(f"\n[laporan] {args.report_out}")

    return exit_code


if __name__ == "__main__":
    raise SystemExit(main())
