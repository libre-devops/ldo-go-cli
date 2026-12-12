"""Writes python.json: what the Python ldo's core.field_paths gives for many inputs.

    <ldo-cli>/.venv/bin/python testdata/python.py > testdata/python.json

python_test.go reads the file and holds this package to it: parsing, the path written back,
every match and each error in full. The inputs are the hand-picked ones below and generated
ones, which a seed keeps the same from run to run.

    python.py --count 40000 --seed 11 > /tmp/more.json

writes more of them, for a longer comparison: point FIELDPATHS_PYTHON_CASES at the file and
run the package's tests.

Each case is a document and a path, and under "python" the display of the path with its
matches, or the error: its kind (input or not-found), message and hint. "key_paths" is
key_path's result for a path and a key.

A float JSON cannot hold (nan, inf) is written as {"\\u0000float": "nan"}; everything else
is plain JSON, a float always with a point or an exponent, so that 1 is told from 1.0.
"""

import argparse
import copy
import json
import math
import random
import sys

from libre_devops_helpers.core import field_paths
from libre_devops_helpers.core.errors import InputError, NotFoundError

SENTINEL = "\u0000float"

KEYS = [
    "a",
    "b",
    "c",
    "name",
    "id",
    "k",
    "v",
    "x",
    "items",
    "tags",
    "severity",
    "n",
    "display name",
    "@odata.context",
    "a.b",
    'q"k',
    "it's",
    "back\\slash",
    "",
    "0",
    "-1",
    "\u00e9",
    "na\u00efve",
    "\u65e5\u672c",
    "\U0001f600",
    "a b",
    "[0]",
    "a[b]",
    "~",
    "a/b",
    "m~n",
    "~0",
    "~1",
    "-",
    "01",
    "1",
    "tab\there",
    "nl\nx",
    "\u00a0",
    "x\u2028y",
    "\u200b",
    "k=v",
    "%s",
    "%d%%",
    "$connections",
    "a]",
    "]",
    "[",
    "'",
    '"',
    "\\",
    '\\"',
    "/",
    "~01",
    "a~1b",
    "\u3000",
    "\x1f",
    "\x85",
    "A",
    "Name",
]
SCALARS = [
    None,
    True,
    False,
    0,
    1,
    -1,
    2,
    3,
    1.0,
    0.0,
    -0.0,
    1.5,
    2.0,
    2**53,
    2**53 + 1,
    float(2**53),
    10**25,
    1e25,
    10**310,
    "",
    "a",
    "b",
    "1",
    "true",
    "\u00e9",
    "x y",
    0.1,
    1e-7,
    123456789012345678901234567890,
    -5,
    "null",
    "%s",
]
ODD = [float("nan"), float("inf"), float("-inf")]


def enc(value):
    """value with the floats JSON cannot hold written as the sentinel."""
    if isinstance(value, dict):
        return {key: enc(item) for key, item in value.items()}
    if isinstance(value, (list, tuple)):
        return [enc(item) for item in value]
    if isinstance(value, float) and not math.isfinite(value):
        return {SENTINEL: "nan" if math.isnan(value) else ("inf" if value > 0 else "-inf")}
    return value


def scalar(r, odd=0.02):
    if r.random() < odd:
        return r.choice(ODD)
    return r.choice(SCALARS)


def doc(r, depth=0, keys=KEYS, odd=0.02, wide=4):
    roll = r.random()
    if depth >= 4 or roll < 0.3:
        return scalar(r, odd)
    if roll < 0.7:
        count = r.randint(0, wide)
        return {r.choice(keys): doc(r, depth + 1, keys, odd, wide) for _ in range(count)}
    return [doc(r, depth + 1, keys, odd, wide) for _ in range(r.randint(0, wide))]


# Field paths --------------------------------------------------------------------------

PATH_CHARS = list(".[]\"'\\ -0123456789ab") + [
    "\t",
    "\n",
    "\u00a0",
    "\u00e9",
    "\u65e5",
    "\U0001f600",
    "\u2028",
    "\x1f",
    "+",
    "_",
]


def written_key(r, key, first):
    plain = bool(field_paths._PLAIN_KEY.fullmatch(key))
    roll = r.random()
    if plain and roll < 0.6:
        return key if first and r.random() < 0.6 else "." + key
    if roll < 0.85:
        return '["' + key.replace("\\", "\\\\").replace('"', '\\"') + '"]'
    return "['" + key.replace("\\", "\\\\").replace("'", "\\'") + "']"


def good_path(r, document):
    """A path that walks the document (mostly), written every way a path can be."""
    parts = []
    node = document
    for _ in range(r.randint(0, 5)):
        first = not parts
        if isinstance(node, dict) and node and r.random() < 0.85:
            if r.random() < 0.15:
                parts.append("[]")
                node = r.choice(list(node.values()))
                continue
            key = r.choice(list(node))
            parts.append(written_key(r, key, first))
            node = node[key]
        elif isinstance(node, list) and node and r.random() < 0.85:
            if r.random() < 0.25:
                parts.append("[]")
                node = r.choice(node)
                continue
            index = r.randrange(-len(node), len(node))
            parts.append(f"[{index}]")
            node = node[index]
        elif r.random() < 0.3:
            # A step that may well find nothing.
            parts.append(
                r.choice([written_key(r, r.choice(KEYS), first), f"[{r.randint(-6, 6)}]", "[]"])
            )
            break
        else:
            break
    return "".join(parts) or "."


def mutated(r, text):
    chars = list(text)
    for _ in range(r.randint(1, 3)):
        roll = r.random()
        at = r.randint(0, len(chars))
        if roll < 0.4:
            chars.insert(at, r.choice(PATH_CHARS))
        elif roll < 0.7 and chars:
            del chars[min(at, len(chars) - 1)]
        elif chars:
            chars[min(at, len(chars) - 1)] = r.choice(PATH_CHARS)
    return "".join(chars)


def paths_outcome(document, path):
    try:
        steps = field_paths.parse(path)
    except InputError as exc:
        return {"error": {"kind": "input", "message": str(exc), "hint": exc.hint}}
    found = {"display": field_paths.display(steps)}
    try:
        matches = field_paths.resolve(document, steps)
    except NotFoundError as exc:
        found["error"] = {"kind": "not-found", "message": str(exc), "hint": exc.hint}
        return found
    found["matches"] = [{"path": match.path, "value": enc(match.value)} for match in matches]
    return found


HAND_PATHS = [
    ".",
    " . ",
    "\x1f.",
    " ",
    "",
    "..",
    ".[0]",
    "a.[0]",
    "[][]",
    "[].a",
    ".a.b",
    "a[]b",
    '["x"]["y"]',
    '["x"].y',
    '["x"]y',
    "a[99999999999999999999999]",
    "a[-0]",
    "a[007]",
    "a[-007]",
    "a\u00a0b",
    "a.\u3000",
    "\u00e9.\u00fc[0]x",
    '["a\\',
    '["a"]b',
    "['a\\'b'].c",
    '["a\nb"]',
    "[\u0663]",
    "a[+1]",
    "a[-]",
    "a[",
    "a[]",
    "[",
    "]",
    '["',
    "['",
    '[""]',
    "['']",
    '["\\\\"]',
    '["\\""]',
    "['\\\\']",
    '["a\\nb"]',
    "\U0001f600.\U0001f600 x",
    "a\x85b",
    "a\u200bb",
    "x\U000e0001\ue000 y",
    "it's",
    'say"hi',
    "a'b c",
    "a\"b'c d",
    "a\\b c",
    "a\tb",
    "a\x00b c",
    "a\x7fb c",
    "k=v",
    "$connections.office365",
    "-1",
    "0",
    "a.0.b",
    "a.-",
    "%s %d",
    "items[-1]",
    "items[].name",
    "tags[0]",
    "tags[-9223372036854775808]",
    "tags[9223372036854775807]",
    "tags[9223372036854775808]",
    "tags[-9223372036854775809]",
    "tags[00]",
    "tags[-00]",
    "tags[0][0]",
    "n.x",
    "n[]",
    "n[0]",
]


def paths(r, count):
    cases = []
    base = {
        "a": {"b": [1, {"c": None}]},
        "tags": ["x", "y"],
        "n": None,
        "items": [{"name": "one"}, {"name": 2}, 3],
    }
    for path in HAND_PATHS:
        cases.append({"document": base, "path": path})
    for size in (0, 1, 19, 20, 21, 25):
        cases.append({"document": {f"k{n:02}": n for n in range(size)}, "path": "nope"})
        cases.append({"document": {"l": list(range(size))}, "path": "l[99]"})
    for value in SCALARS + ODD:
        cases.append({"document": {"a": value}, "path": "a.b"})
        cases.append({"document": value, "path": "[0]"})
        cases.append({"document": value, "path": "."})
    while len(cases) < count:
        document = doc(r)
        roll = r.random()
        if roll < 0.45:
            path = good_path(r, document)
        elif roll < 0.8:
            path = mutated(r, good_path(r, document))
        else:
            path = "".join(r.choice(PATH_CHARS) for _ in range(r.randint(0, 8)))
        cases.append({"document": document, "path": path})
    for case in cases:
        before = copy.deepcopy(case["document"])
        case["python"] = paths_outcome(case["document"], case["path"])
        assert json.dumps(enc(before)) == json.dumps(enc(case["document"]))
        case["document"] = enc(case["document"])
    key_paths = []
    for path in ("", "a", 'a["b.c"]', "a[0]"):
        for key in KEYS + ["plain", "a\u00a0b", "x\ty", "\u65e5\u672c\u8a9e", 'a\\"b']:
            key_paths.append({"path": path, "key": key, "python": field_paths.key_path(path, key)})
    return {
        "about": "What the Python ldo's core.field_paths gives: for each case a document and a "
        "path, and under python the display of the path with its matches, or the error "
        "(input or not-found, with its message and hint). key_paths is key_path's result.",
        "cases": cases,
        "key_paths": key_paths,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--count", type=int, default=500)
    parser.add_argument("--seed", type=int, default=7)
    chosen = parser.parse_args()
    found = paths(random.Random(chosen.seed), chosen.count)
    json.dump(found, sys.stdout, ensure_ascii=True, separators=(",", ":"))
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
