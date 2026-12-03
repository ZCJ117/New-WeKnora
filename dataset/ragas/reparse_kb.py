#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Trigger reparse for every completed document in the configured KB.

Usage:
  python reparse_kb.py --dry-run   # list targets only
  python reparse_kb.py             # POST /knowledge/{id}/reparse for each
"""

import argparse
import sys
import time

from ragas_eval import BASE, find_kb, list_paged, login


def main():
    parser = argparse.ArgumentParser(description="Reparse the RAGAS knowledge base")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--timeout", type=int, default=1800)
    args = parser.parse_args()

    s = login()
    kb = find_kb(s)
    knowledge = [k for k in list_paged(
        s, f"{BASE}/knowledge-bases/{kb['id']}/knowledge", {})
        if k.get("parse_status") == "completed"]
    if not knowledge:
        sys.exit("no completed documents found")
    for k in knowledge:
        print(f"target: {k.get('title')} ({k['id']})")
    if args.dry_run:
        return
    for k in knowledge:
        r = s.post(f"{BASE}/knowledge/{k['id']}/reparse", timeout=60)
        r.raise_for_status()
        print(f"reparse requested: {k.get('title')}")

    time.sleep(15)  # let the queue pick the tasks up before polling
    deadline = time.time() + args.timeout
    pending = {k["id"] for k in knowledge}
    while pending and time.time() < deadline:
        current = {k["id"]: k for k in list_paged(
            s, f"{BASE}/knowledge-bases/{kb['id']}/knowledge", {})}
        pending = {kid for kid in pending
                   if (current.get(kid) or {}).get("parse_status")
                   not in ("completed", "failed")}
        print(f"pending: {len(pending)}")
        if pending:
            time.sleep(10)
    if pending:
        sys.exit(f"timeout waiting for: {sorted(pending)}")
    print("all documents reparsed")


if __name__ == "__main__":
    main()
