#!/usr/bin/env python3
"""Compile an app.yaml into the engine's spec.json.

    python3 compile.py ../../docs/plans/rak-engine/sidhpura.app.yaml pb_hooks/spec.json

v0 checks only what the prototype needs to boot: every ref names a
collection, every flow's transitions name a `to`, every role a `from`.
"""
import json
import sys

import yaml


def fail(msg):
    sys.exit("app.yaml: " + msg)


def main(src, dst):
    spec = yaml.safe_load(open(src, encoding="utf-8"))
    cols = spec.get("collections") or {}
    for role, d in (spec.get("roles") or {}).items():
        if "from" not in d:
            fail(f"role {role} has no from")
    for name, c in cols.items():
        for f, d in (c.get("fields") or {}).items():
            if d.get("type") == "ref" and d.get("to") not in cols and d.get("to") != "users":
                fail(f"{name}.{f} refers to {d.get('to')}, which is no collection")
        for fl, flow in (c.get("flows") or {}).items():
            for t, tr in flow["transitions"].items():
                if "to" not in tr:
                    fail(f"{name}.{fl}.{t} has no to")
    json.dump(spec, open(dst, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    print(f"{dst}: {len(cols)} collections")


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2])
