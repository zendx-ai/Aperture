#!/usr/bin/env python3
"""Create a whole-.app manifest; never follow a link outside the bundle."""
import argparse
import hashlib
import json
from pathlib import Path

from export_common import bundle_manifest

parser = argparse.ArgumentParser()
parser.add_argument('bundle', type=Path)
parser.add_argument('output', type=Path)
args = parser.parse_args()
try:
    encoded = bundle_manifest(args.bundle.resolve(strict=True))
except RuntimeError as error:
    raise SystemExit(str(error))
args.output.write_bytes(encoded)
entries = json.loads(encoded)
print(json.dumps({'manifest': str(args.output), 'sha256': hashlib.sha256(encoded).hexdigest(),
                  'entries': len(entries), 'bytes': sum(entry.get('size', 0) for entry in entries)}))
