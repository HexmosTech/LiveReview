#!/usr/bin/env python3
"""Send a signed AppSumo licensing webhook to a LOCAL LiveReview server (manual testing only).

Signs exactly like AppSumo: lowercase_hex(HMAC_SHA256(key, X-Appsumo-Timestamp + raw body)).
The key is read from the APPSUMO_PRIVATE_KEY environment variable and never printed.

Examples:
  export APPSUMO_PRIVATE_KEY=local-test-key        # same value the server runs with
  K=$(python3 -c 'import uuid;print(uuid.uuid4())')
  scripts/appsumo_webhook.py purchase   --key $K --tier 1
  scripts/appsumo_webhook.py activate   --key $K --tier 1
  scripts/appsumo_webhook.py upgrade    --key $K2 --prev $K --tier 2
  scripts/appsumo_webhook.py deactivate --key $K
  scripts/appsumo_webhook.py activate   --key $K --tier 1 --test          # test:true, must change nothing
  scripts/appsumo_webhook.py activate   --key $K --tier 1 --bad-signature # expect 401
  scripts/appsumo_webhook.py activate   --key $K --tier 1 --age-sec 600   # expect 401 (stale)
  scripts/appsumo_webhook.py activate   --key $K --tier 1 --parent $K0    # add-on, expect addon_ignored
"""
import argparse
import hashlib
import hmac
import json
import os
import sys
import time
import urllib.error
import urllib.request

EVENTS = ("purchase", "activate", "upgrade", "downgrade", "deactivate", "migrate", "bogus")


def main() -> int:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("event", choices=EVENTS)
    p.add_argument("--key", required=True, help="license_key (UUID)")
    p.add_argument("--prev", help="prev_license_key for upgrade/downgrade")
    p.add_argument("--parent", help="parent_license_key (makes it an add-on event)")
    p.add_argument("--tier", type=int)
    p.add_argument("--status", default=None, help="license_status (ignored by the server; default per event)")
    p.add_argument("--test", action="store_true", help="send test:true")
    p.add_argument("--created-at-ms", type=int, help="override created_at (ordering tests)")
    p.add_argument("--age-sec", type=int, default=0, help="backdate X-Appsumo-Timestamp by N seconds")
    p.add_argument("--bad-signature", action="store_true")
    p.add_argument("--url", default="http://localhost:8888/api/v1/webhooks/appsumo")
    a = p.parse_args()

    secret = os.environ.get("APPSUMO_PRIVATE_KEY", "")
    if not secret:
        print("APPSUMO_PRIVATE_KEY is not set", file=sys.stderr)
        return 2
    if not a.url.startswith(("http://localhost", "http://127.0.0.1")):
        print("refusing: this script only targets a local server", file=sys.stderr)
        return 2

    now_ms = int(time.time() * 1000)
    status = a.status or {"purchase": "inactive", "deactivate": "deactivated"}.get(a.event, "active")
    body = {
        "license_key": a.key,
        "event": a.event,
        "event_timestamp": now_ms,
        "created_at": a.created_at_ms or now_ms,
        "license_status": status,
        "extra": {"reason": "local test"},
    }
    if a.tier is not None:
        body["tier"] = a.tier
    if a.prev:
        body["prev_license_key"] = a.prev
    if a.parent:
        body["parent_license_key"] = a.parent
    if a.test:
        body["test"] = True
    raw = json.dumps(body, separators=(",", ":")).encode()

    ts = str(now_ms - a.age_sec * 1000)
    sig = hmac.new(secret.encode(), ts.encode() + raw, hashlib.sha256).hexdigest()
    if a.bad_signature:
        sig = "0" * 64

    # nosemgrep: python.lang.security.audit.dynamic-urllib-use-detected.dynamic-urllib-use-detected -- local CLI test script; a.url is a --url flag the developer running it types themselves, never external input.
    req = urllib.request.Request(a.url, data=raw, method="POST", headers={
        "Content-Type": "application/json",
        "X-Appsumo-Timestamp": ts,
        "X-Appsumo-Signature": sig,
    })
    try:
        # nosemgrep: python.lang.security.audit.dynamic-urllib-use-detected.dynamic-urllib-use-detected -- same local CLI test script; req's URL is the developer's own --url flag, never external input.
        with urllib.request.urlopen(req, timeout=30) as r:
            code, text = r.status, r.read().decode(errors="replace")
    except urllib.error.HTTPError as e:
        code, text = e.code, e.read().decode(errors="replace")
    print(f"{a.event} {a.key} -> HTTP {code} {text}")
    return 0 if 200 <= code < 300 else 1


if __name__ == "__main__":
    sys.exit(main())
