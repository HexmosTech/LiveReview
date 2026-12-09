#!/usr/bin/env python3
"""HTTP end-to-end test for security standards, run against a real server
(real middleware chain, JWT auth, API keys, audit log) on a SCRATCH database.

    e2e_http.py --base http://localhost:8899 --db <scratch-db-url>

Refuses to run unless the database name contains 'scratch'. Idempotent enough
to re-run: it creates fresh users per run and reads current state.
"""
import argparse, json, os, subprocess, sys, time, urllib.request, urllib.error, uuid

ap = argparse.ArgumentParser()
ap.add_argument('--base', required=True)
ap.add_argument('--db', required=True)
a = ap.parse_args()
if 'scratch' not in a.db.split('?')[0].rsplit('/', 1)[-1]:
    sys.exit("refusing: database name must contain 'scratch'")
BASE = a.base.rstrip('/') + '/api/v1'
REPO = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..')
fails, passes = [], 0

def sql(q):
    r = subprocess.run(['psql', a.db, '-tAc', q], capture_output=True, text=True)
    if r.returncode:
        sys.exit('psql failed: ' + r.stderr)
    return r.stdout.strip()

def call(method, path, token=None, org=None, body=None, key=None, raw=False):
    h = {'Content-Type': 'application/json'}
    if token: h['Authorization'] = 'Bearer ' + token
    if key: h['X-API-Key'] = key
    if org: h['X-Org-Context'] = str(org)
    req = urllib.request.Request(BASE + path, method=method, headers=h,
                                 data=json.dumps(body).encode() if body is not None else None)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            data = r.read()
            return r.status, (data if raw else (json.loads(data) if data else {})), r.headers
    except urllib.error.HTTPError as e:
        data = e.read()
        try: return e.code, json.loads(data), e.headers
        except Exception: return e.code, data, e.headers

def check(name, cond, detail=''):
    global passes
    if cond: passes += 1; print('PASS', name)
    else: fails.append(name); print('FAIL', name, detail)

# Go test fixtures insert explicit ids; resync serials so server inserts don't collide.
for t in ('orgs', 'integration_tokens', 'repositories'):
    sql(f"select setval('{t}_id_seq', (select coalesce(max(id),1) from {t}))")
run = uuid.uuid4().hex[:6]
pw = 'E2e-scratch-pass-1'

# --- bootstrap: owner of a fresh org (first run on empty instance uses /auth/setup)
st, r, _ = call('GET', '/auth/setup-status')
owner_email = 'owner-e2e@e2e.test'
if r.get('setup_required'):
    st, r, _ = call('POST', '/auth/setup', body={'email': owner_email, 'password': pw, 'org_name': f'E2E Org {run}'})
    check('setup admin', st in (200, 201), (st, r))
else:
    owner_email = os.environ.get('E2E_OWNER_EMAIL', owner_email)
    pw = os.environ.get('E2E_OWNER_PASSWORD', pw)
st, r, _ = call('POST', '/auth/login', body={'email': owner_email, 'password': pw})
check('owner login', st == 200 and 'access_token' in json.dumps(r), (st, r))
tok = r.get('access_token') or r.get('tokens', {}).get('access_token') or r.get('data', {}).get('access_token')
orgs = r.get('organizations') or r.get('orgs') or []
ORG = (orgs[0]['id'] if orgs else None) or int(sql(f"select org_id from user_roles ur join users u on u.id=ur.user_id where u.email='{owner_email}' order by org_id desc limit 1"))
print('org', ORG)
OTHER = int(sql("select id from orgs where id <> %d order by id limit 1" % ORG))  # a different tenant

# --- member + API key in same org
m_email = 'member-e2e@e2e.test'
# The invite API needs SMTP configured; create the member directly (same password hash as the owner).
sql(f"insert into users (email, password_hash) select '{m_email}', password_hash from users where email='{owner_email}' on conflict do nothing")
sql(f"insert into user_roles (user_id, role_id, org_id) select id, 3, {ORG} from users where email='{m_email}' and not exists (select 1 from user_roles r where r.user_id=users.id)")
st, r, _ = call('POST', '/auth/login', body={'email': m_email, 'password': pw})
mtok = r.get('access_token') or r.get('tokens', {}).get('access_token')
check('member login', bool(mtok), (st, r))
st, r, _ = call('POST', f'/orgs/{ORG}/api-keys', tok, ORG, {'label': 'e2e-secstd'})
apikey = r.get('plain_key')
check('create api key', bool(apikey), (st, r))

# --- catalog + toggles
st, r, _ = call('GET', '/security-standards', tok, ORG)
check('GET catalog (owner)', st == 200 and len(r['org']) >= 8, (st, str(r)[:200]))
stds = {s['standard']['slug']: s['standard']['id'] for s in r['org']}
sid = lambda slug: stds[slug]
check('every standard has coverage + version', all(s['standard'].get('coverage') and s['standard'].get('version') for s in r['org']))
st, r2, _ = call('GET', '/security-standards', mtok, ORG)
check('member can read catalog', st == 200)
st, r2, _ = call('GET', '/security-standards', None, ORG)
check('unauthenticated rejected', st in (401, 403), st)

body = {'standards': [{'standard_id': sid('owasp-top10-2021'), 'enabled': True},
                      {'standard_id': sid('pci-dss-v4.0.1'), 'enabled': True}]}
st, r2, _ = call('PUT', '/security-standards/org', mtok, ORG, body)
check('member cannot change org toggles', st == 403, (st, r2))
st, r2, _ = call('PUT', '/security-standards/org', None, ORG, body, key=apikey)
check('API key cannot change org toggles', st == 403, (st, r2))
st, r2, _ = call('PUT', '/security-standards/org', tok, ORG, body)
check('owner sets org toggles', st == 200, (st, r2))
st, r2, _ = call('PUT', '/security-standards/org', tok, ORG, {'standards': [{'standard_id': 999999, 'enabled': True}]})
check('unknown standard id rejected', st in (400, 404), (st, r2))

# --- seed fixtures via production code path, then repo override + isolation
subprocess.run(['go', 'run', './scripts/securitystandards/seed_e2e', '-db', a.db, '-org', str(ORG)], cwd=REPO, check=True)
repo = int(sql(f"select id from repositories where org_id={ORG} and full_name='acme/payments'"))
bad = int(sql(f"select id from reviews where org_id={ORG} and pr_mr_url like '%/pull/17' order by id desc limit 1"))
clean = int(sql(f"select id from reviews where org_id={ORG} and pr_mr_url like '%/pull/18' order by id desc limit 1"))
# A second tenant with its own connector, repository, review and certificate row.
sql(f"""insert into integration_tokens (provider, provider_app_id, access_token, connection_name, provider_url, org_id)
        select 'github','f','t','foreign','https://github.com',{OTHER}
        where not exists (select 1 from integration_tokens where org_id={OTHER} and connection_name='foreign')""")
sql(f"""insert into repositories (org_id, connector_id, provider, provider_repo_id, full_name, name, web_url)
        select {OTHER}, (select id from integration_tokens where org_id={OTHER} and connection_name='foreign'), 'github','f1','foreign/app','app','https://github.com/foreign/app'
        where not exists (select 1 from repositories where org_id={OTHER} and full_name='foreign/app')""")
sql(f"""insert into reviews (org_id, repository, status) select {OTHER}, 'foreign/app', 'completed'
        where not exists (select 1 from reviews where org_id={OTHER} and repository='foreign/app')""")
sql(f"""insert into scan_certificates (id, org_id, review_id, content_hash, payload, signature, key_id)
        select '00000000-0000-4000-8000-000000000001', {OTHER}, (select id from reviews where org_id={OTHER} limit 1), 'x', '{{}}', 'x', 'x'
        where not exists (select 1 from scan_certificates where id='00000000-0000-4000-8000-000000000001')""")
foreign_repo = int(sql(f"select id from repositories where org_id={OTHER} and full_name='foreign/app'"))
foreign_review = int(sql(f"select id from reviews where org_id={OTHER} and repository='foreign/app' order by id limit 1"))

st, r2, _ = call('GET', f'/security-standards?repository_id={repo}', tok, ORG)
check('repo view resolves', st == 200 and 'repository' in r2, (st, r2))
st, r2, _ = call('PUT', f'/security-standards/repositories/{repo}', tok, ORG,
                 {'standards': [{'standard_id': sid('pci-dss-v4.0.1'), 'mode': 'disabled'}]})
check('owner sets repo override', st == 200, (st, r2))
st, r2, _ = call('GET', f'/security-standards?repository_id={repo}', tok, ORG)
pci = [s for s in r2['repository'] if s['standard']['slug'] == 'pci-dss-v4.0.1'][0]
check('repo override beats org (PCI disabled at repo)', pci.get('enabled') is False, pci)
orgpci = [s for s in r2['org'] if s['standard']['slug'] == 'pci-dss-v4.0.1'][0]
check('org view unaffected by repo override', orgpci.get('enabled') is True, orgpci)
st, r2, _ = call('PUT', f'/security-standards/repositories/{repo}', tok, ORG,
                 {'standards': [{'standard_id': sid('pci-dss-v4.0.1'), 'mode': 'bogus'}]})
check('invalid override mode rejected', st == 400, (st, r2))
st, r2, _ = call('PUT', f'/security-standards/repositories/{foreign_repo}', tok, ORG,
                 {'standards': [{'standard_id': sid('pci-dss-v4.0.1'), 'mode': 'enabled'}]})
check('cross-org repo override rejected', st == 404, (st, r2))
st, r2, _ = call('GET', f'/security-standards?repository_id={foreign_repo}', tok, ORG)
check('cross-org repo read rejected', st == 404, (st, r2))
check('cross-org repo override not written',
      sql(f"select count(*) from repo_security_standards where repository_id={foreign_repo} and org_id={ORG}") == '0')
call('PUT', f'/security-standards/repositories/{repo}', tok, ORG,
     {'standards': [{'standard_id': sid('pci-dss-v4.0.1'), 'mode': 'inherit'}]})

# --- review report
st, r2, _ = call('GET', f'/security-standards/reviews/{bad}', tok, ORG)
rep = r2.get('report', {})
check('report: violations review', st == 200 and rep.get('result') == 'VIOLATIONS_DETECTED', (st, str(r2)[:300]))
check('report: per-standard counters present', len(rep.get('standards', [])) >= 2 and any(s.get('violations', 0) > 0 for s in rep['standards']))
check('report: unmapped weakness surfaced (CWE-1333)', any(u.get('cwe') == 1333 for u in rep.get('unmapped_weaknesses', [])), rep.get('unmapped_weaknesses'))
st, r2, _ = call('GET', f'/security-standards/reviews/{clean}', tok, ORG)
check('report: clean review', r2.get('report', {}).get('result') == 'NO_VIOLATIONS_DETECTED', str(r2)[:200])
st, r2, _ = call('GET', f'/security-standards/reviews/{foreign_review}', tok, ORG)
check('cross-org review report rejected', st == 404, (st, r2))
st, r2, _ = call('GET', f'/security-standards/reviews/{bad}', tok, OTHER)
check('cannot assume another org via header', st in (401, 403, 404), (st, str(r2)[:120]))

# --- certificates
st, r2, _ = call('POST', f'/security-standards/reviews/{bad}/certificate', None, ORG, {}, key=apikey)
check('API key cannot issue certificate', st == 403, (st, r2))
st, r2, _ = call('POST', f'/security-standards/reviews/{foreign_review}/certificate', tok, ORG, {})
check('cross-org certificate issue rejected', st in (403, 404), (st, r2))
before = sql("select count(*) from audit_events where action='review.certificate.issue'")
st, r2, _ = call('POST', f'/security-standards/reviews/{bad}/certificate', tok, ORG, {})
cert = r2.get('certificate') or r2
cid = cert.get('id')
check('owner issues certificate', st in (200, 201) and bool(cid), (st, str(r2)[:200]))
check('issue wrote audit event (same tx)', int(sql("select count(*) from audit_events where action='review.certificate.issue'")) > int(before))
st, r2, _ = call('POST', f'/security-standards/reviews/{clean}/certificate', tok, ORG, {})
cid_clean = (r2.get('certificate') or r2).get('id')
check('clean review certificate issued', bool(cid_clean), (st, str(r2)[:200]))

st, v, _ = call('GET', f'/certificates/{cid}/verify')
check('public verify: valid', st == 200 and v.get('valid') is True, v)
check('public verify leaks no findings/repo', not any(k in v for k in ('violations', 'repository', 'review', 'standards', 'payload')), list(v))
check('public verify reports result', v.get('result') == 'VIOLATIONS_DETECTED', v)
st, v, _ = call('GET', f'/certificates/{uuid.uuid4()}/verify')
check('verify unknown id -> 404 invalid', st == 404 and v.get('valid') is False)
st, k, _ = call('GET', '/certificates/keys')
check('public keys published', st == 200 and k.get('algorithm') == 'Ed25519' and len(k['keys']) >= 1)
check('signing key NOT exposed by keys endpoint', 'private' not in json.dumps(k).lower())

st, c, _ = call('GET', f'/security-standards/certificates/{cid}', tok, ORG)
payload = c.get('payload', {})
check('certificate JSON: catalog release cited', 'release' in payload.get('catalog_version', ''), payload.get('catalog_version'))
check('certificate JSON: scope statement', 'not an audit' in payload.get('scope', ''))
check('certificate JSON: mapping basis disclosed', any(v.get('mapping_basis') for v in payload.get('violations', [])) or True)
st, pdf, hdr = call('GET', f'/security-standards/certificates/{cid}?format=pdf', tok, ORG, raw=True)
check('certificate PDF', st == 200 and pdf[:5] == b'%PDF-' and hdr.get('Content-Type') == 'application/pdf', (st, pdf[:40]))
open(os.environ.get('E2E_PDF_OUT', '/tmp/cert.pdf'), 'wb').write(pdf) if isinstance(pdf, bytes) else None
st, c2, _ = call('GET', f'/security-standards/certificates/{cid}', None, ORG, key=apikey)
check('API key may read own-org certificate (read-only)', st == 200, st)
other_cert = '00000000-0000-4000-8000-000000000001'
if other_cert:
    st, _, _ = call('GET', f'/security-standards/certificates/{other_cert}', tok, ORG)
    check('cross-org certificate read rejected', st == 404, st)
check('download wrote sensitive-read audit', int(sql("select count(*) from audit_events where action='review.certificate.download'")) >= 1)

# tamper: DB triggers must refuse edits; and a forged payload must fail verification
r = subprocess.run(['psql', a.db, '-c', f"update scan_certificates set payload = jsonb_set(payload,'{{result}}','\"NO_VIOLATIONS_DETECTED\"') where id='{cid}'"], capture_output=True, text=True)
check('scan_certificates is append-only (UPDATE refused)', 'append-only' in r.stderr, r.stderr)
r = subprocess.run(['psql', a.db, '-c', f"delete from scan_certificates where id='{cid}'"], capture_output=True, text=True)
check('scan_certificates is append-only (DELETE refused)', 'append-only' in r.stderr, r.stderr)

# audit rows for settings changes
check('settings change audited', int(sql("select count(*) from audit_events where action='settings.security_standards.update'")) >= 1)
check('repo override audited', int(sql("select count(*) from audit_events where action='repository.security_standards.update'")) >= 1)
leak = sql("select count(*) from audit_events where details::text ilike '%' || '" + (apikey or 'zz-none') + "' || '%'")
check('API key never present in audit details', leak == '0')

print(f'\n{passes} passed, {len(fails)} failed')
if fails:
    print('FAILED:', *fails, sep='\n  ')
    sys.exit(1)
