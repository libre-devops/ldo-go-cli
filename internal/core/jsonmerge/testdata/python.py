"""Writes python.json: what the Python ldo's core.json_merge gives for many inputs.

    <ldo-cli>/.venv/bin/python testdata/python.py > testdata/python.json

python_test.go reads the file and holds this package to it: the merged document, every
change, and each error in full. The inputs are the hand-picked ones below and generated
ones, which a seed keeps the same from run to run.

    python.py --count 40000 --seed 11 > /tmp/more.json

writes more of them, for a longer comparison: point JSONMERGE_PYTHON_CASES at the file and
run the package's tests.

Each case is its documents, patch, lists (as typed, or null for none) and strict, and under
"python" the result with every change, or the error: its kind (input or strict), message,
hint and unknown changes. "same" is same's answer for each of its values (a row) with each
of them, and "lists" what Lists.parse makes of each text.

A float JSON cannot hold (nan, inf) is written as {"\\u0000float": "nan"}; everything else
is plain JSON, a float always with a point or an exponent, so that 1 is told from 1.0.
"""

import argparse
import copy
import json
import math
import random
import sys

from libre_devops_helpers.core import json_merge
from libre_devops_helpers.core.errors import InputError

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


# Merging ------------------------------------------------------------------------------

MERGE_KEYS = [
    "a",
    "b",
    "c",
    "name",
    "id",
    "k",
    "v",
    "tags",
    "a.b",
    "display name",
    "",
    'q"k',
    "\u00e9",
    "0",
    "A",
    "%s",
]
LISTS = [
    None,
    "replace",
    "append",
    "unique",
    "by-key=name",
    "by-key=id",
    "by-key=k",
    "by-key=\u00e9",
    "by-key=@id",
]
BAD_LISTS = [
    "",
    "append=x",
    "by-key=a.b",
    "by-key=a b",
    "by-key=x\n",
    "by",
    "by-key",
    "by-key=",
    "=",
    "by-key=a=b",
    "unique=x",
    "Append",
    " append",
    "by-key=a'b",
    "by-key=a\u00a0b",
    'by-key=a"b',
    "by-key=[0]",
    "replace ",
    "by-key=\u200b",
    "sideways",
    "by-key=a'b\"c",
    "by-key=\x85",
    "append=",
    "replace=",
    "unique=",
    "by-key=%s",
    "merge\u2028x",
]


def change(found):
    return {
        "path": found.path,
        "kind": found.kind,
        "before": enc(found.before),
        "after": enc(found.after),
        "document": found.document,
    }


def overlay(r, base, depth=0):
    """A document that mostly lines up with base, so that merging does something."""
    roll = r.random()
    if isinstance(base, dict) and roll < 0.8:
        result = {}
        for key, item in base.items():
            keep = r.random()
            if keep < 0.45:
                result[key] = overlay(r, item, depth + 1)
            elif keep < 0.55:
                result[key] = None
            elif keep < 0.65:
                result[key] = copy.deepcopy(item)
        for _ in range(r.randint(0, 2)):
            result[r.choice(MERGE_KEYS)] = doc(r, depth + 1, MERGE_KEYS)
        if r.random() < 0.3:
            result = dict(r.sample(list(result.items()), len(result)))
        return result
    if isinstance(base, list) and roll < 0.8:
        result = []
        for item in base:
            keep = r.random()
            if keep < 0.4:
                result.append(overlay(r, item, depth + 1))
            elif keep < 0.6:
                result.append(copy.deepcopy(item))
        for _ in range(r.randint(0, 2)):
            result.append(keyed(r) if r.random() < 0.5 else doc(r, depth + 1, MERGE_KEYS))
        return result
    if roll < 0.9:
        return same_but_spelt_otherwise(r, base)
    return doc(r, depth + 1, MERGE_KEYS)


def same_but_spelt_otherwise(r, value):
    if isinstance(value, bool) or value is None:
        return r.choice([value, int(value) if value is not None else 0, value])
    if isinstance(value, int) and abs(value) < 2**60:
        return r.choice([value, float(value), value + 1])
    if isinstance(value, float) and math.isfinite(value) and value == int(value):
        return r.choice([value, int(value)])
    return copy.deepcopy(value)


def keyed(r):
    """An item of a list merged by key."""
    item = {
        r.choice(["name", "id", "k"]): r.choice(
            [1, 1.0, "one", "two", 2, True, None, [1], {"a": 1}]
        )
    }
    for _ in range(r.randint(0, 2)):
        item[r.choice(MERGE_KEYS)] = doc(r, 3, MERGE_KEYS)
    return item


def merge_base(r):
    roll = r.random()
    if roll < 0.15:
        return [keyed(r) for _ in range(r.randint(0, 4))]
    if roll < 0.25:
        return doc(r, 3, MERGE_KEYS)
    base = doc(r, 0, MERGE_KEYS, wide=5)
    if isinstance(base, dict) and r.random() < 0.5:
        base[r.choice(["tags", "items"])] = [keyed(r) for _ in range(r.randint(0, 4))]
    return base


def merge_outcome(case):
    try:
        lists = json_merge.Lists.parse(case["lists"]) if case["lists"] is not None else None
        merged = json_merge.merge(
            case["documents"], patch=case["patch"], lists=lists, strict=case["strict"]
        )
    except json_merge.StrictMergeError as exc:
        return {
            "error": {
                "kind": "strict",
                "message": str(exc),
                "hint": exc.hint,
                "unknown": [change(c) for c in exc.unknown],
            }
        }
    except InputError as exc:
        return {"error": {"kind": "input", "message": str(exc), "hint": exc.hint}}
    return {"result": enc(merged.document), "changes": [change(c) for c in merged.changes]}


def merge(r, count):
    cases = []
    hand = [
        ([], False, None, False),
        ([], True, "append", True),
        ([{"a": 1}], False, None, False),
        ([{"a": 1}], True, None, True),
        ([{"a": 1}, {"a": 2}], True, "append", False),
        ([{"a": 1}, {"a": 2}], True, "unique", False),
        ([{"a": 1}, {"a": 2}], True, "by-key=a", False),
        ([{"a": 1}, {"a": 2}], True, "replace", False),
        ([1, 2], False, None, True),
        ([[1], [1.0, 2]], False, "unique", False),
        ([[1], []], False, "append", False),
        ([{"a": 1}, {"a": 1.0}], False, None, False),
        ([{"a": [1, 2]}, {"a": [1.0, 2.0]}], False, None, False),
        ([{"frequency": 1}, {"frequncy": 2}, {"x": {"y": 1}}], False, None, True),
        ([{"a": 1}, {"b": None}], True, None, True),
        ([{"a": 1}, {"": 1, "a.b": 2, "c d": {"e": None}}], True, None, True),
        ([[{"n": 1}], [{"n": 1, "v": 2}, {"n": 3}]], False, "by-key=n", False),
        ([{"a": float("nan")}, {"a": float("nan")}], False, None, False),
        ([{"a": float("inf")}, {"a": float("inf")}], False, None, False),
        ([{"a": 10**400}, {"a": float("inf")}], False, None, False),
        ([{"a": 2**53 + 1}, {"a": float(2**53)}], False, None, False),
        ([{"a": 2**53}, {"a": float(2**53)}], False, None, False),
        ([{"a": True}, {"a": 1}], False, None, False),
        ([{"a": 0}, {"a": False}], True, None, False),
        ([{"a": 0}, {"a": -0.0}], False, None, False),
        ([{"a": {"b": None}}, {"a": {"b": None}}], True, None, True),
        ([1, {"a": None, "b": {"c": None, "d": [None, {"e": None}]}}], True, None, True),
        ([{"z": 1, "a": 2}, {"a": 3, "y": 4, "z": 5, "b": 6}], False, None, False),
        ([{"z": 1, "a": 2}, {"a": None, "y": 4, "z": 5, "b": None}, {"a": 7}], True, None, False),
        (
            [
                {"l": [{"name": "x", "v": 1}, {"name": "x", "v": 2}, 3]},
                {
                    "l": [
                        {"name": "x", "v": 9},
                        {"name": "y"},
                        {"name": "y", "z": 1},
                        3,
                        {"other": 1},
                    ]
                },
            ],
            False,
            "by-key=name",
            True,
        ),
        (
            [{"l": [1, [2], {"a": 1, "b": 2}]}, {"l": [1.0, [2.0], {"b": 2, "a": 1}, True, "1"]}],
            False,
            "unique",
            False,
        ),
        ([None, None], False, None, False),
        ([None, {"a": None}], True, None, True),
        ([{}, []], False, "append", False),
    ]
    for documents, patch, lists, strict in hand:
        cases.append({"documents": documents, "patch": patch, "lists": lists, "strict": strict})
    for text in BAD_LISTS:
        cases.append(
            {"documents": [{"a": [1]}, {"a": [2]}], "patch": False, "lists": text, "strict": False}
        )
    while len(cases) < count:
        base = merge_base(r)
        documents = [base]
        for _ in range(r.choice([0, 1, 1, 1, 1, 2, 2, 3])):
            documents.append(overlay(r, r.choice(documents)))
        patch = r.random() < 0.4
        lists = r.choice(LISTS) if not patch or r.random() < 0.1 else None
        if r.random() < 0.02:
            lists = r.choice(BAD_LISTS)
        cases.append(
            {"documents": documents, "patch": patch, "lists": lists, "strict": r.random() < 0.35}
        )
    for case in cases:
        before = json.dumps(enc(case["documents"]))
        case["python"] = merge_outcome(case)
        assert before == json.dumps(enc(case["documents"])), case
        case["documents"] = enc(case["documents"])
    values = (
        SCALARS
        + ODD
        + [
            [],
            {},
            [1],
            [1.0],
            [1, 2],
            [2, 1],
            {"a": 1},
            {"a": 1.0},
            {"a": 1, "b": 2},
            {"b": 2, "a": 1},
            {"a": [1, {"b": None}]},
            {"a": [1.0, {"b": None}]},
            [True],
            [1, [2.0]],
            [1.0, [2]],
            {"0": 1},
            [None],
            {"a": None},
            {"b": None},
        ]
    )
    same = {
        "values": enc(values),
        "python": [[json_merge.same(left, right) for right in values] for left in values],
    }
    lists = []
    for text in BAD_LISTS + [t for t in LISTS if t] + ["by-key=" + key for key in KEYS]:
        try:
            parsed = json_merge.Lists.parse(text)
            lists.append({"text": text, "python": {"mode": parsed.mode, "key": parsed.key}})
        except InputError as exc:
            lists.append(
                {"text": text, "python": {"error": {"message": str(exc), "hint": exc.hint}}}
            )
    return {
        "about": "What the Python ldo's core.json_merge gives: for each case its documents, "
        "patch, lists (as typed, or null for none) and strict, and under python the result "
        "with every change, or the error (input or strict, with its message, hint and "
        "unknown changes). same is same's answer for each value (a row) with each value, "
        "and lists what Lists.parse makes of each text.",
        "cases": cases,
        "same": same,
        "lists": lists,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--count", type=int, default=260)
    parser.add_argument("--seed", type=int, default=7)
    chosen = parser.parse_args()
    found = merge(random.Random(chosen.seed), chosen.count)
    json.dump(found, sys.stdout, ensure_ascii=True, separators=(",", ":"))
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
