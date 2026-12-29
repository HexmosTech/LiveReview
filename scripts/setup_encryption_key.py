#!/usr/bin/env python3
"""One-time setup of ENCRYPTION_KEY for the raw-deploy environments.

The GitHub variables (see ghsm.py) are the stored copy of each deploy env file.
This adds a key to the ones that lack it, updates only those variables and writes
the local copy. An existing key is never replaced: data encrypted with it would
become unreadable. The key itself is never printed.
"""

from __future__ import annotations

import argparse
import base64
import json
import re
import secrets
import sys
from datetime import datetime, timezone

import ghsm

# Files in one group are deployed to the same server and database, so they share a key.
GROUPS = ((".env.prod", ".env.prod.low-pricing"), (".env.staging",))
KEY_LINE = re.compile(r"^[ \t]*(?:export[ \t]+)?ENCRYPTION_KEY[ \t]*=[ \t]*[\"']?([^\"'\r\n#]*)", re.M)


def current_key(text: str) -> str:
	found = KEY_LINE.findall(text)
	return found[-1].strip() if found else ""


def set_variable(repo: str, name: str, value: str) -> None:
	result = ghsm._run_gh(["variable", "set", name, "--body", value], repo)
	if result.returncode != 0:
		raise RuntimeError(f"failed to save {name}: {result.stderr.strip()}")


def setup(repo: str) -> None:
	ghsm._ensure_gh_exists()
	root = ghsm._repo_root()
	manifest = json.loads(ghsm._fetch_variable(repo, ghsm.MANIFEST_VAR))
	entries = {e["path"]: e for e in manifest["files"]}

	# Read and validate everything before changing anything.
	plan = []
	for group in GROUPS:
		texts = {}
		for path in group:
			raw = base64.b64decode(ghsm._fetch_variable(repo, entries[path]["variable"]), validate=True)
			if ghsm._sha256_bytes(raw) != entries[path]["sha256"]:
				raise RuntimeError(f"integrity check failed for {path}")
			texts[path] = raw.decode()
		keys = {current_key(t) for t in texts.values()} - {""}
		if len(keys) > 1:
			raise RuntimeError(f"{' and '.join(group)} have different ENCRYPTION_KEY values but share a database")
		if keys and not re.fullmatch(r"[0-9a-fA-F]{64}", next(iter(keys))):
			raise RuntimeError(f"ENCRYPTION_KEY in {' / '.join(group)} is not 64 hex characters; fix it by hand")
		plan.append((texts, keys.pop() if keys else secrets.token_hex(32)))

	ghsm._create_backup(root, [root / p for group in GROUPS for p in group])
	for texts, key in plan:
		for path, text in texts.items():
			if current_key(text):
				print(f"- {path}: already has a key, left unchanged")
			else:
				body = KEY_LINE.sub("", text).rstrip("\n")
				text = (
					f"{body}\n\n# Encrypts secrets stored in the database. Never change or remove it.\n"
					f"ENCRYPTION_KEY={key}\n"
				)
				raw = text.encode()
				encoded = base64.b64encode(raw).decode()
				if len(encoded) > ghsm.MAX_VAR_BODY_BYTES:
					raise RuntimeError(f"{path} is too large for a GitHub variable")
				set_variable(repo, entries[path]["variable"], encoded)
				entries[path].update(sha256=ghsm._sha256_bytes(raw), size=len(raw))
				manifest["updated_at"] = datetime.now(timezone.utc).isoformat()
				set_variable(repo, ghsm.MANIFEST_VAR, json.dumps(manifest, separators=(",", ":"), sort_keys=True))
				print(f"- {path}: key created and saved to {entries[path]['variable']}")
			ghsm._atomic_write_bytes(root / path, text.encode())
	print("Done. The keys are stored in the GitHub variables; keep a second copy in the team password manager.")


def main() -> int:
	parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
	parser.add_argument("--repo", default="HexmosTech/LiveReview")
	try:
		setup(parser.parse_args().repo)
	except (RuntimeError, KeyError, ValueError) as exc:
		print(f"error: {exc}", file=sys.stderr)
		return 1
	return 0


if __name__ == "__main__":
	sys.exit(main())
