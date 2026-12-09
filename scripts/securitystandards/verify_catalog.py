#!/usr/bin/env python3
"""Independent re-verification of the *official* mappings in catalog.json.

Re-fetches the primary sources (OWASP Top 10 category pages, MITRE CWE Top 25,
OWASP ASVS 4.0.3 CSV) and diffs them against internal/securitystandards/
data/catalog.json. It never reads data/sources/, so it cannot share an
extraction mistake with build_catalog.py. Exit 1 on any mismatch.

Derived mappings (PCI DSS, NIST, ISO) have no official source and are out of
scope here by definition; they are checked structurally by the Go tests.

Usage: verify_catalog.py [--report PATH]
"""
import csv, io, json, os, re, sys, urllib.request

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', 'internal', 'securitystandards', 'data')
catalog = json.load(open(os.path.join(ROOT, 'catalog.json')))

def fetch(url):
    req = urllib.request.Request(url, headers={'User-Agent': 'livereview-catalog-verify/1'})
    with urllib.request.urlopen(req, timeout=60) as r:
        return r.read().decode('utf-8', 'replace')

def owasp_cwes(html):
    """CWE ids in the page body's 'List of Mapped CWEs' section."""
    idx = [m.start() for m in re.finditer(r'List of Mapped CWEs', html)]
    if not idx:
        return None
    body = html[idx[-1]:]            # the nav also contains the heading; the body is last
    end = re.search(r'<h2|</article>', body[20:])
    body = body[: (end.start() + 20) if end else len(body)]
    return {int(x) for x in re.findall(r'CWE-(\d+)', body)} | \
           {int(x) for x in re.findall(r'definitions/(\d+)\.html', body)}

problems, checked = [], 0

for std in catalog['standards']:
    slug = std['slug']
    if slug.startswith('owasp-top10-'):
        for c in std['controls']:
            want = owasp_cwes(fetch(c['source_url']))
            have = {m['cwe'] for m in c['mappings']}
            checked += 1
            if want is None:
                problems.append(f"{slug} {c['control_ref']}: no 'List of Mapped CWEs' on {c['source_url']}")
            elif want != have:
                problems.append(f"{slug} {c['control_ref']}: missing {sorted(want-have)} extra {sorted(have-want)}")
    elif slug == 'cwe-top25-2025':
        html = fetch('https://cwe.mitre.org/top25/archive/2025/2025_cwe_top25.html')
        want = {int(x) for x in re.findall(r'data/definitions/(\d+)\.html', html)}
        have = {m['cwe'] for c in std['controls'] for m in c['mappings']}
        checked += 1
        if want != have:
            problems.append(f"{slug}: missing {sorted(want-have)} extra {sorted(have-want)}")
    elif slug == 'owasp-asvs-4.0.3':
        raw = fetch('https://raw.githubusercontent.com/OWASP/ASVS/v4.0.3/4.0/docs_en/'
                    'OWASP%20Application%20Security%20Verification%20Standard%204.0.3-en.csv')
        want = {}
        for row in csv.DictReader(io.StringIO(raw)):
            for x in re.findall(r'\d+', row['cwe'] or ''):
                want.setdefault(row['req_id'].lstrip('Vv'), set()).add(int(x))
        have = {c['control_ref'].replace('v4.0.3-', ''): {m['cwe'] for m in c['mappings']} for c in std['controls']}
        checked += 1
        for ref in sorted(set(want) | set(have)):
            if want.get(ref, set()) != have.get(ref, set()):
                problems.append(f"{slug} {ref}: csv {sorted(want.get(ref, []))} catalog {sorted(have.get(ref, []))}")
        # every official mapping must be marked official
    # basis labelling: only the publishers above may claim 'official'
    official_ok = slug.startswith('owasp-') or slug == 'cwe-top25-2025'
    for c in std['controls']:
        for m in c['mappings']:
            if (m['basis'] == 'official') != official_ok:
                problems.append(f"{slug} {c['control_ref']} CWE-{m['cwe']}: basis {m['basis']} inconsistent with publisher")

print(f"checked {checked} official sources/pages against catalog.json")
if problems:
    print(f"{len(problems)} problem(s):")
    for p in problems:
        print(" -", p)
    sys.exit(1)
print("OK: every official mapping matches its primary source; basis labels consistent")
