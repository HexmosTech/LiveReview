#!/usr/bin/env python3
"""Builds internal/securitystandards/data/catalog.json from the cited
primary-source extracts in data/sources/. Re-run after refreshing a source.

Mapping bases:
  official - the publisher's own document lists the CWE for the control
             (OWASP Top 10 2021/2025, ASVS 4.0.3 CSV, MITRE CWE Top 25).
  derived  - LiveReview-authored: NO official CWE crosswalk exists for PCI DSS,
             NIST SSDF/800-53 or ISO 27001. Each carries a derivation_note.
"""
import json, re, os, sys

root = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', 'internal', 'securitystandards', 'data')
src = lambda n: json.load(open(os.path.join(root, 'sources', n)))
owasp, cwe_asvs, proc = src('owasp_top10.json'), src('cwe25_asvs.json'), src('process_standards.json')

VETTED_AT = '2026-12-09T00:00:00Z'
VETTED_BY = ('automated extraction by LiveReview engineering assistant from the cited source; '
             'human security sign-off pending')

def cwe_int(x):
    return int(re.sub(r'\D', '', str(x)))

def m(cwe, basis, source, version, note=''):
    return dict(cwe=cwe, basis=basis, derivation_note=note, source=source,
                source_version=version, vetted_at=VETTED_AT, vetted_by=VETTED_BY)

standards = []
cwes_2021, cwes_2025 = {}, {}

# --- OWASP Top 10 (official: "List of Mapped CWEs" on each category page) ---
for s in owasp['standards']:
    ctls = []
    for c in s['controls']:
        ids = sorted({cwe_int(x) for x in c['cwes']})
        (cwes_2021 if s['version'] == '2021' else cwes_2025)[c['control_ref']] = set(ids)
        ctls.append(dict(control_ref=c['control_ref'], title=c['title'], source_url=c['source_url'],
                         mappings=[m(i, 'official', c['source_url'] + ' (List of Mapped CWEs)', s['version']) for i in ids]))
    standards.append(dict(slug=s['slug'], name=s['name'], version=s['version'], publisher='OWASP Foundation',
                          source_url=s['source_url'], coverage='full', controls=ctls))

# --- MITRE CWE Top 25 ---
t = cwe_asvs['cwe_top25']
ctls = []
for c in t['cwes']:
    i = cwe_int(c['id'])
    ctls.append(dict(control_ref=f'CWE-{i}', title=c['name'],
                     source_url=f'https://cwe.mitre.org/data/definitions/{i}.html',
                     mappings=[m(i, 'official', t['source_url'], str(t['year']))]))
standards.append(dict(slug='cwe-top25-2025', name='CWE Top 25 Most Dangerous Software Weaknesses', version=str(t['year']),
                      publisher='MITRE', source_url=t['source_url'], coverage='full', controls=ctls))

# --- OWASP ASVS 4.0.3 (official CSV 'cwe' column). 5.0.0 ships no CWE mapping. ---
a = cwe_asvs['asvs']
ctls = []
for r in a['requirements']:
    if not r.get('cwes'):
        continue
    ctls.append(dict(control_ref=r['control_ref'], title=r['title'], source_url=a['source_url'],
                     mappings=[m(cwe_int(x), 'official', a['source_url'] + ' (cwe column)', a['version']) for x in r['cwes']]))
standards.append(dict(slug='owasp-asvs-4.0.3', name='OWASP ASVS', version='4.0.3', publisher='OWASP Foundation',
                      source_url='https://github.com/OWASP/ASVS/releases/tag/v4.0.3_release', coverage='partial', controls=ctls))

# --- Derived mappings (no official crosswalk exists) ---
all_owasp = set().union(*cwes_2021.values(), *cwes_2025.values())
injection = cwes_2021['A03:2021']
access = cwes_2021['A01:2021'] | cwes_2021['A07:2021']
crypto = cwes_2021['A02:2021']
buffer_cwes = {119, 120, 121, 122, 125, 787}

def pc(source_hint):
    return source_hint

pci = {c['control_ref']: c for c in proc['standards'][0]['controls']}
pci_src = pci['6.2.4']['source_url']
pci_map = {}
for cwe in injection: pci_map[cwe] = "6.2.4 'injection attacks': CWE is in OWASP Top 10 2021 A03 Injection's official mapped-CWE list."
for cwe in access:    pci_map.setdefault(cwe, "6.2.4 'attacks on access control mechanisms': CWE is in OWASP Top 10 2021 A01/A07's official mapped-CWE list.")
for cwe in crypto:    pci_map.setdefault(cwe, "6.2.4 'attacks on cryptography usage': CWE is in OWASP Top 10 2021 A02's official mapped-CWE list.")
for cwe in buffer_cwes: pci_map.setdefault(cwe, "6.2.4 'attacks on data and data structures / buffer handling': memory-safety CWE chosen by LiveReview; PCI DSS cites no CWEs.")
standards.append(dict(
    slug='pci-dss-v4.0.1', name='PCI DSS', version='4.0.1', publisher='PCI Security Standards Council',
    source_url='https://www.pcisecuritystandards.org/document_library/', coverage='partial',
    controls=[dict(control_ref='6.2.4', title=pci['6.2.4']['title'], source_url=pci_src,
                   mappings=[m(c, 'derived', pci_src, '4.0.1', n) for c, n in sorted(pci_map.items())])]))

ssdf = {c['control_ref']: c for c in proc['standards'][1]['controls']}
secure_coding = all_owasp
standards.append(dict(
    slug='nist-ssdf-1.1', name='NIST SP 800-218 SSDF', version='1.1', publisher='NIST',
    source_url='https://csrc.nist.gov/pubs/sp/800/218/final', coverage='partial',
    controls=[dict(control_ref='PW.5', title=ssdf['PW.5']['title'], source_url=ssdf['PW.5']['source_url'],
                   mappings=[m(c, 'derived', ssdf['PW.5']['source_url'], '1.1',
                               'PW.5 (secure coding practices): a code defect of a weakness class OWASP lists in its Top 10 (2021/2025) indicates the practice was not followed. NIST publishes no CWE crosswalk.')
                             for c in sorted(secure_coding)])]))

n53 = {c['control_ref']: c for c in proc['standards'][4]['controls']}
standards.append(dict(
    slug='nist-sp-800-53-r5', name='NIST SP 800-53', version='Rev 5', publisher='NIST',
    source_url='https://csrc.nist.gov/pubs/sp/800/53/r5/upd1/final', coverage='partial',
    controls=[dict(control_ref='SI-10', title=n53['SI-10']['title'], source_url=n53['SI-10']['source_url'],
                   mappings=[m(c, 'derived', n53['SI-10']['source_url'], 'Rev 5',
                               'SI-10 (information input validation): CWE is in OWASP Top 10 2021 A03 Injection list, i.e. a missing/incorrect input validation weakness. NIST publishes no CWE crosswalk.')
                             for c in sorted(injection)])]))

iso = {c['control_ref']: c for c in proc['standards'][2]['controls']}
standards.append(dict(
    slug='iso-iec-27001-2022', name='ISO/IEC 27001:2022 Annex A', version='2022', publisher='ISO/IEC',
    source_url='https://www.iso.org/standard/82875.html', coverage='partial',
    controls=[dict(control_ref='A.8.28', title=iso['A.8.28']['title'], source_url=iso['A.8.28']['source_url'],
                   mappings=[m(c, 'derived', iso['A.8.28']['source_url'], '2022',
                               'A.8.28 (secure coding): weakness class listed in OWASP Top 10 2021/2025. ISO publishes no CWE crosswalk; control title NOT verified against the licensed ISO text (iso.org inaccessible during research).')
                             for c in sorted(secure_coding)])]))

out = dict(generated_at='2026-12-09T00:00:00Z', standards=standards)
json.dump(out, open(os.path.join(root, 'catalog.json'), 'w'), indent=1, sort_keys=False)
print('standards', len(standards), 'mappings', sum(len(c['mappings']) for s in standards for c in s['controls']))
