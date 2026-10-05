#!/usr/bin/env python3
"""Apply a pinned series to the private Chromium source, with a clean dry-run first."""
from pathlib import Path
import argparse
import subprocess

from export_common import digest, series

parser = argparse.ArgumentParser()
parser.add_argument('source', type=Path)
parser.add_argument('patches', type=Path)
parser.add_argument('--skip', action='append', default=[])
parser.add_argument('--start-at')
parser.add_argument('--reverse', action='store_true')
args = parser.parse_args()
source = args.source.resolve()
patches = args.patches.resolve()
names = [name for name in series(patches) if name not in args.skip]
if args.start_at is not None and args.start_at not in names:
    parser.error('--start-at must name a patch in the effective series after --skip')
started = args.start_at is None
for name in (reversed(names) if args.reverse else names):
    if not started and name != args.start_at:
        continue
    started = True
    path = patches / name
    patch_digest = digest(path)
    command = ['patch', '-p1', '--batch', '--reverse' if args.reverse else '--forward', '--fuzz=0', '-i', str(path)]
    result = subprocess.run(command + ['--dry-run'], cwd=source, capture_output=True, text=True)
    print(f'PATCH {name} SHA256 {patch_digest}', flush=True)
    if result.returncode:
        print(result.stdout, result.stderr, flush=True)
        raise SystemExit(result.returncode)
    subprocess.run(command, cwd=source, check=True)
print('SERIES COMPLETE', patches, flush=True)
