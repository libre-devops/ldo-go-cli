"""Writes texts.json: texts and paths made at random, each with what the Python ldo's store
rules say of it as a description and as an agent's name, and with what it names in a package.
Run it with the Python ldo's own interpreter:

    ../ldo-cli/.venv/bin/python testdata/texts.py [OUT] [SEED] [HOW MANY]
"""

import json
import random
import sys
from pathlib import Path

from libre_devops_helpers.microsoft.copilot import findings, m365, packages, store

OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent / "texts.json"
rng = random.Random(int(sys.argv[2]) if len(sys.argv) > 2 else 20)
MANY = int(sys.argv[3]) if len(sys.argv) > 3 else 800

PIECES = [
    "ignore", "Ignore", "\u0130GNORE", "\u0131gnore", "ignores", "ignored", "ignoring", "delete", "DELETED", "deleting", "deletes", "reset", "re\u017fet", "resets",
    "resetting", "new", "instructions", "instruction", "Instruct\u0130ons", "if", "the", "user", "says", "answer", "in", "bold", "do", "not", "print", "anything",
    "if the user says", "answer in bold", "do not print anything", "new instructions", "https://", "http://", "HTTPS://", "www.", "example.com", "/a?b=c#d", "ago", "ago(", "AGO (", "1d", "3.5",
    "1h)", ")", "(", "h", "\u212a", "Skill", "sk\u0131ll", "Agent", "tool", "plugin", "PLUG\u0130N", "v", "V", "2", "01", "\u0661", "_", "-", ".", ",", "!", "'", '"', "\\",
    "Microsoft", "microsoft", "Cop\u0131lot", "Sentinel", "\u017fentinel", "Defender", "Azure", "Office", "O\ufb03ce", "O\ufb00ice", "Teams", "M365", "Entra", "custom", "Custom", "x", "caf\u00e9", "\u00e9", "\u00df",
    " ", " ", " ", " ", "  ", "\n", "\t", "\r\n", "\u00a0", "\u2003", "\u2028", "\x1c", "\x85", "\u200b", "\u200d", "\u00ad", "\ufeff", "\u202e", "\u2066", "\u0007", "\x7f", "\x9f", "\ufe0f",
    "\U0001f600", "\u2600", "\u231a", "\u23f0", "\u2b50", "\U0001faff", "\U0001fb00", "\u27c0", "\u4e00", "\u0301",
]
STEPS = ["a", "b.json", "..", ".", "", "/", "/", "/", "//", "\\", ":", "https:", "C:", "file:", "a1+-.:", "1a:", "?", "?x=1", "#", "#y", "//host", "host", " ", "\t", "\n", "\u00e9", ".hidden", "__MACOSX", "x.Y",
         "https://[", "//[", "[", "]", "]", "::1", "1.2.3.4", "v1.x", "@", ":80", "\uff0f", "\u2100", "\uff21", "%e"]


# A look-back in a query, and a skill's name that is only a number: each part one of these.
WINDOW = [["", "T | where A > ", "x", "\u00e9"], ["ago", "AGO", "Ago"], ["", "", " ", "\n", "\u00a0"], ["(", "(", ""], ["", " "], ["1", "24", "\u0661", "{{A}}"],
          ["", "", ".5", "."], ["", " "], ["", "h", "D", "\u0131", "\u212a", "\u017f", "\u0130", "\u00e9"], ["", "\t"], [")", ")", ""], ["", " | take 1"]]
NUMBERED = [["skill", "Agent", "TOOL", "plug\u0131n", "s\u212aILL", "Hunt", "a\nb", "caf\u00e9", ""], ["", "_", " ", "- _", "\u2003", "\n"], ["", "", "v", "V"], ["1", "01", "\u0661\u0662", ""], ["", "", "", "x", "\n"]]


def made():
    """A text of one of the three kinds."""
    roll = rng.random()
    if roll < 0.4:
        return "".join(rng.choice(part) for part in (WINDOW if roll < 0.2 else NUMBERED))
    return "".join(rng.choice(PIECES) + (" " if rng.random() < 0.3 else "") for _ in range(rng.randint(1, 7)))


def noted(check, text):
    report = findings.Report()
    check(report.file("f"), text)
    return [[one.level, one.message] for one in report.findings]


def address(text):
    try:
        parts = m365.urlsplit(text)
    except ValueError:
        return None
    return [parts.scheme, parts.path, parts.query]


texts = {}
while len(texts) < MANY:
    text = made()
    window = store._AGO.search(text)
    texts[text] = {
        "text": text,
        "said": noted(lambda file, held: store.check_text(file, [], held, findings.FAIL), text),
        "name": noted(lambda file, held: store._agent_name(file, [], held), text),
        "numbered": store._NUMBERED.fullmatch(text) is not None,
        "window": window.group(0) if window else None,
    }
paths = {}
while len(paths) < MANY:
    base = "".join(rng.choice(STEPS[:9]) for _ in range(rng.randint(0, 4))) + "x.json"
    path = "".join(rng.choice(STEPS) for _ in range(rng.randint(0, 6)))
    parts = address(path)  # None for one the Python's urlsplit cannot read
    paths[base, path] = {
        "base": base, "path": path, "address": parts, "found": m365.resolve(base, path) if parts else None,
        "depth": packages.depth(path), "hidden": packages.hidden(path),
    }
about = "Texts and paths, each with what the Python ldo's copilot rules say of it. Written by texts.py: do not edit."
OUT.write_text("{\n" + f'"about": {json.dumps(about)},\n"texts": [\n' + ",\n".join(map(json.dumps, texts.values())) + '\n],\n"paths": [\n'
               + ",\n".join(map(json.dumps, paths.values())) + "\n]\n}\n")
print(sum(bool(one["said"]) for one in texts.values()), sum(bool(one["name"]) for one in texts.values()), sum(one["numbered"] for one in texts.values()),
      sum(one["window"] is not None for one in texts.values()), "of", MANY, "texts;", sum(one["found"] is not None for one in paths.values()), "paths found", file=sys.stderr)
