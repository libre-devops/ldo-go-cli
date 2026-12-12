"""Writes python.json: what the Python ldo's core.json_patch gives for many inputs.

    <ldo-cli>/.venv/bin/python testdata/python.py > testdata/python.json

python_test.go reads the file and holds this package to it: the patched document, or the
message and hint refusing the patch. The inputs are the hand-picked ones below and generated
ones, which a seed keeps the same from run to run.

    python.py --count 40000 --seed 11 > /tmp/more.json

writes more of them, for a longer comparison: point JSONPATCH_PYTHON_CASES at the file and
run the package's tests.

Each case is a document and a patch, and under "python" the result, or the error: its
message and hint.

A float JSON cannot hold (nan, inf) is written as {"\\u0000float": "nan"}; everything else
is plain JSON, a float always with a point or an exponent, so that 1 is told from 1.0.
"""

import argparse
import copy
import json
import math
import random
import sys

from libre_devops_helpers.core import json_patch
from libre_devops_helpers.core.errors import InputError, LdoError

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


# Patching -----------------------------------------------------------------------------
def same_but_spelt_otherwise(r, value):
    if isinstance(value, bool) or value is None:
        return r.choice([value, int(value) if value is not None else 0, value])
    if isinstance(value, int) and abs(value) < 2**60:
        return r.choice([value, float(value), value + 1])
    if isinstance(value, float) and math.isfinite(value) and value == int(value):
        return r.choice([value, int(value)])
    return copy.deepcopy(value)


OPS = ["add", "remove", "replace", "move", "copy", "test"]


def pointers(document, prefix=""):
    """Every pointer into the document, as RFC 6901 writes them."""
    found = [prefix]
    if isinstance(document, dict):
        for key, item in document.items():
            found.extend(pointers(item, prefix + "/" + key.replace("~", "~0").replace("/", "~1")))
    elif isinstance(document, list):
        for index, item in enumerate(document):
            found.extend(pointers(item, f"{prefix}/{index}"))
    return found


def at(document, pointer):
    node = document
    for part in pointer.split("/")[1:]:
        part = part.replace("~1", "/").replace("~0", "~")
        node = node[int(part)] if isinstance(node, list) else node[part]
    return node


POINTER_TAILS = [
    "/-",
    "/0",
    "/1",
    "/2",
    "/9",
    "/00",
    "/01",
    "/-1",
    "/1.0",
    "/+1",
    "/ 1",
    "/1e0",
    "/a",
    "/new",
    "/",
    "//",
    "/~0",
    "/~1",
    "/~01",
    "/a~1b",
    "/m~0n",
    "/\u00e9",
    "/99999999999999999999999",
    "/\u0663",
    "/0\n",
]
BAD_POINTERS = [
    "a",
    "a/b",
    "~",
    "/~",
    "/a~",
    "/~2",
    "/a~b",
    "/~~",
    "~0",
    "-",
    " /a",
    "/a/~x/0",
    "#/a",
    "/~0~",
    "/~1~0~",
]
POINTER_CHARS = list("/~01-a") + ["\u00e9", " "]


def pointer(r, known):
    roll = r.random()
    if roll < 0.55:
        return r.choice(known)
    if roll < 0.85:
        return r.choice(known) + r.choice(POINTER_TAILS)
    if roll < 0.93:
        return r.choice(BAD_POINTERS)
    return "".join(r.choice(POINTER_CHARS) for _ in range(r.randint(0, 6)))


def good_change(r, document):
    """A change that can be made (nearly always): each op where it applies."""
    known = pointers(document)
    inside = [found for found in known if found]
    op = r.choice(OPS if inside else ["add", "replace", "test", "copy"])
    if op == "test":
        where = r.choice(known)
        return {
            "op": op,
            "path": where,
            "value": same_but_spelt_otherwise(r, copy.deepcopy(at(document, where))),
        }
    if op in ("remove", "replace"):
        where = r.choice(inside) if inside else ""
        change = {"op": op, "path": where}
        if op == "replace":
            change["value"] = doc(r, 2, KEYS, odd=0.01)
        return change
    # add, copy and move put something under a map or a list there is
    parents = [found for found in known if isinstance(at(document, found), (dict, list))]
    if not parents or r.random() < 0.05:
        target = ""
    else:
        parent = r.choice(parents)
        held = at(document, parent)
        if isinstance(held, list):
            target = parent + "/" + r.choice(["-", str(r.randint(0, len(held)))])
        else:
            key = r.choice(list(held) + [r.choice(KEYS)]) if held else r.choice(KEYS)
            target = parent + "/" + key.replace("~", "~0").replace("/", "~1")
    if op == "add":
        return {"op": op, "path": target, "value": doc(r, 2, KEYS, odd=0.01)}
    return {
        "op": op,
        "from": r.choice(inside if op == "move" and inside else known),
        "path": target,
    }


def one_change(r, document, good=False):
    if good:
        return good_change(r, document)
    known = pointers(document)
    op = r.choice(OPS)
    change = {"op": op, "path": pointer(r, known)}
    if op in ("move", "copy"):
        change["from"] = pointer(r, known)
    if op in ("add", "replace"):
        change["value"] = doc(r, 2, KEYS, odd=0.01)
    if op == "test":
        try:
            held = at(document, change["path"])
            change["value"] = (
                same_but_spelt_otherwise(r, copy.deepcopy(held)) if r.random() < 0.7 else doc(r, 2)
            )
        except (KeyError, IndexError, ValueError, TypeError):
            change["value"] = doc(r, 2)
    roll = r.random()
    if roll < 0.03:
        del change[r.choice(list(change))]
    elif roll < 0.05:
        change["op"] = r.choice(["Add", "", None, 1, ["add"], {"op": "add"}, "delete", True])
    elif roll < 0.07:
        change[r.choice(["path", "from"])] = r.choice([None, 1, ["/a"], {"a": 1}, True, 1.5])
    elif roll < 0.08:
        return r.choice([None, 1, "add", ["op", "add"], True, 1.5])
    elif roll < 0.10:
        change["extra"] = 1
    if r.random() < 0.2:
        change = dict(r.sample(list(change.items()), len(change)))
    return change


def patch_outcome(document, patch):
    try:
        return {"result": enc(json_patch.apply(document, patch))}
    except InputError as exc:
        return {"error": {"message": str(exc), "hint": exc.hint}}


def patch(r, count):
    cases = []
    base = {
        "name": "rule",
        "tags": ["a", "b"],
        "alert": {"severity": "low"},
        "a/b": 1,
        "m~n": 2,
        "flag": True,
        "count": 1,
        "": {"": 0},
        "\u00e9": [[1, 2], {"k": None}],
    }
    hand = [
        None,
        {},
        "x",
        1,
        True,
        [],
        [[]],
        [None],
        [1],
        ["add"],
        [{}],
        [{"op": "add"}],
        [{"op": "add", "path": "/x"}],
        [{"op": "nope", "path": "/x"}],
        [{"op": "add", "path": "x", "value": 1}],
        [{"op": "add", "path": "/~", "value": 1}],
        [{"op": "add", "path": "/~2", "value": 1}],
        [{"op": "add", "path": "/a~", "value": 1}],
        [{"op": "move", "path": "/x"}],
        [{"op": "copy", "path": "/x", "from": 1}],
        [{"op": "move", "path": "/x", "from": "y"}],
        [{"op": "move", "path": "/x", "from": "/~"}],
        [{"op": "move", "from": "", "path": ""}],
        [{"op": "move", "from": "", "path": "/x"}],
        [{"op": "copy", "from": "", "path": "/x"}],
        [{"op": "copy", "from": "", "path": ""}],
        [{"op": "move", "from": "/alert", "path": "/alert/severity"}],
        [{"op": "move", "from": "/alert", "path": "/alert"}],
        [{"op": "move", "from": "/alert", "path": "/alert/x/y"}],
        [{"op": "move", "from": "/name", "path": "/tags/-"}],
        [{"op": "move", "from": "/name", "path": "/nope/x"}],
        [{"op": "move", "from": "/tags/0", "path": "/tags/1"}],
        [{"op": "move", "from": "/tags/0", "path": "/tags/2"}],
        [{"op": "move", "from": "/tags/0", "path": "/tags/-"}],
        [{"op": "copy", "from": "/tags", "path": "/tags/0"}],
        [
            {"op": "copy", "from": "/alert", "path": "/alert/again"},
            {"op": "add", "path": "/alert/again/x", "value": 1},
        ],
        [{"op": "remove", "path": ""}],
        [{"op": "remove", "path": "/"}],
        [{"op": "remove", "path": "//"}],
        [{"op": "replace", "path": "", "value": None}],
        [{"op": "replace", "path": "/", "value": 5}],
        [{"op": "test", "path": "", "value": base}],
        [{"op": "test", "path": "/count", "value": 1.0}],
        [{"op": "test", "path": "/count", "value": True}],
        [{"op": "test", "path": "/flag", "value": 1}],
        [{"op": "test", "path": "/alert", "value": {"severity": "low"}}],
        [{"op": "test", "path": "/tags", "value": ["b", "a"]}],
        [{"op": "test", "path": "/tags/-", "value": 1}],
        [{"op": "test", "path": "/a~1b", "value": 1}, {"op": "test", "path": "/m~0n", "value": 2}],
        [
            {"op": "add", "path": "/tags/-", "value": "c"},
            {"op": "add", "path": "/tags/3", "value": "d"},
            {"op": "add", "path": "/tags/5", "value": "e"},
        ],
        [{"op": "add", "path": "/tags/01", "value": "c"}],
        [{"op": "add", "path": "/tags/-1", "value": "c"}],
        [{"op": "add", "path": "/tags/99999999999999999999999", "value": "c"}],
        [{"op": "remove", "path": "/tags/-"}],
        [{"op": "replace", "path": "/tags/-", "value": 1}],
        [{"op": "replace", "path": "/tags/2", "value": 1}],
        [{"op": "replace", "path": "/nope", "value": 1}],
        [{"op": "add", "path": "/name/x", "value": 1}],
        [{"op": "add", "path": "/nope/x", "value": 1}],
        [{"op": "add", "path": "/count/x/y", "value": 1}],
        [{"op": "remove", "path": "/count/x"}],
        [{"op": "replace", "path": "/count/x", "value": 1}],
        [{"op": "add", "path": "/~01", "value": 1}],
        [{"op": "add", "path": "/a~1b/c", "value": 1}],
        [{"op": "add", "path": "/x~0~1y", "value": 1}, {"op": "remove", "path": "/x~0~1y/z"}],
        [{"op": "add", "path": "/name", "value": 1}, {"op": "remove", "path": "/nope"}],
        [
            {"op": "add", "path": "", "value": {"x": {"y": 1}}},
            {"op": "add", "path": "/x/z", "value": 2},
            {"op": "copy", "from": "/x", "path": "/w"},
        ],
        [
            {"op": "add", "path": "/new", "value": {"x": [1]}},
            {"op": "add", "path": "/new/x/-", "value": 2},
            {"op": "move", "from": "/new/x", "path": "/moved"},
        ],
        [{"op": "add", "path": "/name", "value": None, "extra": 1}],
        [{"op": "test", "path": "/name"}],
        [{"op": "replace", "path": "/name"}],
        [{"op": "remove", "path": "/name", "value": 1}],
        [{"op": "add", "path": "//", "value": 1}],
        [{"op": "add", "path": "/", "value": 1}],
        [{"op": "add", "path": "//x", "value": 1}],
        [{"op": "add", "path": "/\u00e9/0/-", "value": 3}, {"op": "remove", "path": "/\u00e9/1/k"}],
        [
            {"op": "add", "path": "/count", "value": float("nan")},
            {"op": "test", "path": "/count", "value": float("nan")},
        ],
        [
            {"op": "add", "path": "/count", "value": float("inf")},
            {"op": "test", "path": "/count", "value": float("inf")},
        ],
        [
            {"op": "add", "path": "/count", "value": 2**53 + 1},
            {"op": "test", "path": "/count", "value": float(2**53)},
        ],
        [
            {"op": "add", "path": "/count", "value": 10**400},
            {"op": "test", "path": "/count", "value": float("inf")},
        ],
    ]
    for one in hand:
        cases.append({"document": copy.deepcopy(base), "patch": one})
    for document in (None, 1, "x", [], {}, [1, [2, [3]]]):
        for one in (
            [{"op": "add", "path": "/-", "value": 1}],
            [{"op": "add", "path": "/0", "value": 1}],
            [{"op": "test", "path": "", "value": document}],
            [{"op": "remove", "path": "/0"}],
            [{"op": "add", "path": "/a", "value": 1}],
        ):
            cases.append({"document": document, "patch": one})
    while len(cases) < count:
        document = doc(r, 0, KEYS, odd=0.01, wide=5)
        made = []
        current = copy.deepcopy(document)
        mostly_good = r.random() < 0.6
        for _ in range(r.randint(0, 6)):
            one = one_change(r, current, good=mostly_good and r.random() < 0.9)
            made.append(one)
            try:
                current = json_patch.apply(current, [copy.deepcopy(one)])
            except LdoError:
                if r.random() < 0.7:
                    break
        cases.append({"document": document, "patch": made})
    for case in cases:
        before = json.dumps(enc(case["document"]))
        given = copy.deepcopy(case["patch"])
        case["python"] = patch_outcome(case["document"], case["patch"])
        assert before == json.dumps(enc(case["document"])), case
        case["document"] = enc(case["document"])
        # The Python lays a change's value into the result as it is, so a later change can
        # write into the patch given: what is recorded is the patch as it was given.
        case["patch"] = enc(given)
    return {
        "about": "What the Python ldo's core.json_patch gives: for each case a document and a "
        "patch, and under python the result, or the message and hint refusing it.",
        "cases": cases,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--count", type=int, default=330)
    parser.add_argument("--seed", type=int, default=7)
    chosen = parser.parse_args()
    found = patch(random.Random(chosen.seed), chosen.count)
    json.dump(found, sys.stdout, ensure_ascii=True, separators=(",", ":"))
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
