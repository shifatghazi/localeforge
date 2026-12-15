#!/usr/bin/env python3
"""Generate a pseudo-locale from a Qt Linguist .ts file.

Pseudo-localization replaces every translation with an accented, ~35% longer
version of the English source, e.g. "Open Charge Port" -> "[Öþéñ Çĥåŕĝé Þöŕţ~~~~~]".
Loading that build on the vehicle UI surfaces three classes of bugs before
any real translation exists:

  * hard-coded strings (they stay plain English),
  * truncation/overflow (German and Finnish often run 30%+ longer),
  * broken placeholders or markup (they are preserved, so the build must still render).

Strings with a "maxlen=N" developer comment are padded only up to their budget,
and the script reports strings whose English source already uses >75% of it.

Usage:
    python3 tools/pseudolocalize.py samples/vehicle_ui_de.ts --glossary samples/glossary.json -o build/vehicle_ui_qps.ts
"""
from __future__ import annotations

import argparse
import json
import re
import sys
import xml.etree.ElementTree as ET
from pathlib import Path

ACCENTS = str.maketrans(
    "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ",
    "åƀçđéƒĝĥîĵķļɱñöþǫŕšţûṽŵẋýžÅƁÇĐÉƑĜĤÎĴĶĻṀÑÖÞǪŔŠŢÛṼŴẊÝŽ",
)
# Same placeholder/markup patterns as internal/qa (Qt %1/%L1/%n, printf, {name}, tags).
PROTECTED = re.compile(r"%L?\d+|%n|%[-+0#]*\d*(?:\.\d+)?[sdifuxXc@]|\{[A-Za-z0-9_]+\}|</?[A-Za-z][A-Za-z0-9]*\s*/?>")
MAXLEN = re.compile(r"maxlen\s*[=:]\s*(\d+)", re.IGNORECASE)
EXPANSION = 0.35
TIGHT_BUDGET = 0.75


def protected_pattern(do_not_translate: list[str]) -> re.Pattern[str]:
    """Placeholders, tags and glossary do-not-translate terms (longest first)."""
    terms = sorted(do_not_translate, key=len, reverse=True)
    parts = [re.escape(t) for t in terms] + [PROTECTED.pattern]
    return re.compile("|".join(parts))


def pseudo(text: str, max_len: int | None = None, protected: re.Pattern[str] = PROTECTED) -> str:
    """Accent everything except protected spans, then pad."""
    out, last = [], 0
    for m in protected.finditer(text):
        out.append(text[last:m.start()].translate(ACCENTS))
        out.append(m.group())
        last = m.end()
    out.append(text[last:].translate(ACCENTS))
    body = "".join(out)

    pad = round(len(text) * EXPANSION)
    if max_len:
        pad = min(pad, max_len - len(body) - 2)
        if pad < 0:  # no room even for brackets: keep it within budget
            return body[:max_len]
    return f"[{body}{'~' * pad}]"


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("ts_file", type=Path)
    ap.add_argument("-o", "--output", type=Path, required=True)
    ap.add_argument("--locale", default="qps_PLOC", help="locale code written to the file (default qps_PLOC)")
    ap.add_argument("--glossary", type=Path, help="glossary JSON; do_not_translate terms are kept verbatim")
    args = ap.parse_args(argv)

    dnt = json.loads(args.glossary.read_text()).get("do_not_translate", []) if args.glossary else []
    protected = protected_pattern(dnt)

    tree = ET.parse(args.ts_file)
    root = tree.getroot()
    root.set("language", args.locale)

    count, tight = 0, []
    for context in root.iter("context"):
        ctx_name = context.findtext("name", "")
        for msg in context.iter("message"):
            source = msg.findtext("source", "")
            notes = " ".join(filter(None, [msg.findtext("comment"), msg.findtext("extracomment")]))
            m = MAXLEN.search(notes)
            max_len = int(m.group(1)) if m else None
            if max_len and len(source) > max_len * TIGHT_BUDGET:
                tight.append((ctx_name, source, len(source), max_len))

            tr = msg.find("translation")
            if tr is None:
                tr = ET.SubElement(msg, "translation")
            if tr.get("type") in ("vanished", "obsolete"):
                continue
            tr.text = pseudo(source, max_len, protected)
            tr.attrib.pop("type", None)  # pseudo strings ship as finished
            count += 1

    args.output.parent.mkdir(parents=True, exist_ok=True)
    ET.indent(tree, space="    ")
    with args.output.open("wb") as f:
        f.write(b'<?xml version="1.0" encoding="utf-8"?>\n<!DOCTYPE TS>\n')
        tree.write(f, encoding="utf-8", xml_declaration=False)

    print(f"wrote {count} pseudo-localized strings to {args.output}")
    if tight:
        print(f"\n{len(tight)} string(s) already use >{int(TIGHT_BUDGET * 100)}% of their length budget in English;"
              " translations will likely overflow:")
        for ctx, src, n, limit in tight:
            print(f"  {ctx}: {src!r} ({n}/{limit} chars)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
