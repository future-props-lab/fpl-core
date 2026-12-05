"""Freeze source safe_load scalar resolution and actual Skill metadata outcomes."""

import base64
import json
import re
from pathlib import Path

import yaml
from dsh_core_worker.integrations.clients.skill_archive import SkillArchiveStager
from dsh_core_worker.integrations.contracts.errors import IntegrationValidationError

ROOT = Path(__file__).resolve().parents[1] / "internal/integrations/skillarchive"


def re2(pattern):
    if not pattern.flags & re.VERBOSE:
        return pattern.pattern
    out = []
    in_class = False
    escaped = False
    for char in pattern.pattern:
        if escaped:
            out.append(char)
            escaped = False
            continue
        if char == "\\":
            out.append(char)
            escaped = True
            continue
        if char == "[":
            in_class = True
        elif char == "]":
            in_class = False
        if char.isspace() and not in_class:
            continue
        if char == "#" and not in_class:
            raise ValueError("Review new verbose-regex comments")
        out.append(char)
    return "".join(out)


rules = []
seen = set()
for values in yaml.SafeLoader.yaml_implicit_resolvers.values():
    for tag, pattern in values:
        if tag not in seen:
            rules.append(
                {
                    "tag": tag.replace("tag:yaml.org,2002:", "!!"),
                    "pattern": re2(pattern),
                }
            )
            seen.add(tag)
ROOT.mkdir(parents=True, exist_ok=True)
(ROOT / "source-resolvers.json").write_text(
    json.dumps(rules, ensure_ascii=False, indent=2) + "\n"
)


def md(body):
    return ("---\n" + body + "\n---\n# source proof\n").encode()


cases = {
    "plain": md("name: Synthetic\ndescription: Plain text"),
    "folded": md("name: 中文工坊\ndescription: >-\n  第一行\n  第二行"),
    "literal": md("name: Synthetic\ndescription: |\n  Line 1\n  Line 2"),
    "flow": md('{name: Synthetic, description: "Quoted: detail"}'),
    "anchors": md("name: &n Synthetic\ndescription: *n"),
    "merge": md("defaults: &d {name: Synthetic, description: Merged}\n<<: *d"),
    "merge-sequence": md(
        "a: &a {name: First, description: First desc}\nb: &b {name: Second, description: Second desc}\n<<: [*a, *b]"
    ),
    "duplicate": md("name: Old\nname: New\ndescription: Last wins"),
    "nonstr-key": md("123: Other\nname: Synthetic\ndescription: Present"),
    "unknown-tag": md("name: !private Synthetic\ndescription: Text"),
    "unsafe-tag": md("name: !!python/object:os.system {}\ndescription: Text"),
    "explicit-string": md("name: !!str yes\ndescription: !!str 123"),
    "explicit-base60-extra": md(
        "extra: !!int 1:20\nname: Synthetic\ndescription: Text"
    ),
    "merge-explicit-before": md(
        "name: Explicit\ndescription: Explicit desc\na: &a {name: First, description: First desc}\nb: &b {name: Second, description: Second desc}\n<<: [*a, *b]"
    ),
    "merge-explicit-after": md(
        "a: &a {name: First, description: First desc}\nb: &b {name: Second, description: Second desc}\n<<: [*a, *b]\nname: Explicit\ndescription: Explicit desc"
    ),
    "bool-extra": md("extra: !!bool no\nname: Synthetic\ndescription: Text"),
    "float-base60-extra": md(
        "extra: !!float 1:20.5\nname: Synthetic\ndescription: Text"
    ),
    "omap-extra": md(
        "extra: !!omap [{a: one}, {b: two}]\nname: Synthetic\ndescription: Text"
    ),
    "pairs-extra": md(
        "extra: !!pairs [{a: one}, {b: two}]\nname: Synthetic\ndescription: Text"
    ),
    "set-extra": md(
        "extra: !!set {a: null, b: null}\nname: Synthetic\ndescription: Text"
    ),
    "bad-int-extra": md("extra: !!int bad\nname: Synthetic\ndescription: Text"),
    "bad-binary-extra": md("extra: !!binary x\nname: Synthetic\ndescription: Text"),
    "binary-extra": md("extra: !!binary dGV4dA==\nname: Synthetic\ndescription: Text"),
    "date-extra": md("extra: 2026-01-01\nname: Synthetic\ndescription: Text"),
    "bad-yaml": md("name: [invalid\ndescription: Text"),
    "sequence": md("[Synthetic, Text]"),
    "missing-description": md("name: Synthetic"),
    "long-name": md("name: " + ("长" * 121) + "\ndescription: Text"),
    "long-description": md("name: Synthetic\ndescription: " + ("长" * 4001)),
    "name-limit": md("name: " + ("长" * 120) + "\ndescription: Text"),
    "description-limit": md("name: Synthetic\ndescription: " + ("长" * 4000)),
    "unclosed": b"---\nname: Synthetic",
    "invalid-utf8": b"---\nname: \xff\n---",
    "crlf": md("name: Synthetic\ndescription: Text").replace(b"\n", b"\r\n"),
    "unicode-lines": md("name: Synthetic\ndescription: Text").replace(
        b"\n", "\u2028".encode()
    ),
}
for token in [
    "yes",
    "No",
    "ON",
    "off",
    "true",
    "42",
    "01",
    "0o17",
    "0x12",
    "1:20",
    "1.5",
    "1e3",
    "1e+3",
    "1.0e+3",
    "2026-01-01",
    "null",
    "~",
    "<<",
    "=",
]:
    cases["scalar-" + token] = md("name: " + token + "\ndescription: Text")
    cases["quoted-" + token] = md("name: " + json.dumps(token) + "\ndescription: Text")
rows = []
for label, content in cases.items():
    try:
        name, description = SkillArchiveStager._metadata(content)
        row = {
            "label": label,
            "content": base64.b64encode(content).decode(),
            "valid": True,
            "name": name,
            "description": description,
        }
    except (IntegrationValidationError, ValueError):
        row = {
            "label": label,
            "content": base64.b64encode(content).decode(),
            "valid": False,
        }
    rows.append(row)
(ROOT / "source-metadata.json").write_text(
    json.dumps(rows, ensure_ascii=False, indent=2) + "\n"
)
print(f"Extracted {len(rules)} source scalar rules and {len(rows)} metadata outcomes")
