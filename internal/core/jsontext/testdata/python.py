"""Writes python.json: what the Python ldo's core.json_text gives for many texts.

    <ldo-cli>/.venv/bin/python testdata/python.py > testdata/python.json

python_test.go reads the file and holds this package to it: strict reading, repaired
reading, checking, the places of every key and value, and expanding, each compared in
full. The texts are the hand-picked ones below and generated ones, which a seed keeps
the same from run to run.

    python.py --count 20000 --seed 7 > /tmp/more.json

writes generated texts alone, for a longer comparison: point JSONTEXT_PYTHON_CASES at
the file and run the package's tests.

For each text: "strict" and "repaired" are {"documents", "notes"} or {"error",
"repairable", "complete"} ("empty" in place of the last two for the error of an empty
text); "check" is the notes; "schema" is the SHA-256 of the notes of check with a schema
that says something of every key and every value (each note as line:column:severity:
rule:message and a new line), or null where the text is not JSON; "places" is every
key's and value's line and column by document and path; "expanded" is expand([text])
and the count. A document is written with
its types kept ("i12", "f1.5", a JSON string, true, false, null, [..], {..}). Where the
Python raises something it does not mean to (a traceback, for a person), the part is
{"crash": the exception}: the Go has an error or a note there, which its own tests pin.
A character Go strings cannot hold (half a surrogate pair) is written as U+FFFD, which
is how the Go reads one.
"""

import argparse
import hashlib
import json
import math
import random
import sys

from libre_devops_helpers.core import json_text
from libre_devops_helpers.core.errors import InputError
from libre_devops_helpers.core.json_schema import Problem

# What Python did --------------------------------------------------------------------------


def holdable(text):
    """``text`` with each half of a surrogate pair that has no other half as U+FFFD."""
    return text.encode("utf-16-le", "surrogatepass").decode("utf-16-le", "replace")


def typed(value):
    """A document with its types kept, as python_test.go writes one."""
    if value is None:
        return "null"
    if value is True:
        return "true"
    if value is False:
        return "false"
    if isinstance(value, int):
        return f"i{value}"
    if isinstance(value, float):
        if math.isnan(value):
            return "fNaN"
        if math.isinf(value):
            return "fInfinity" if value > 0 else "f-Infinity"
        return f"f{value!r}"
    if isinstance(value, str):
        return json.dumps(holdable(value))
    if isinstance(value, list):
        return "[" + ",".join([typed(item) for item in value]) + "]"
    return "{" + ",".join([f"{typed(key)}:{typed(item)}" for key, item in value.items()]) + "}"


def notes(found):
    return [
        [note.line, note.column, note.severity, note.rule, holdable(note.message)]
        for note in found
    ]


def crash(exc):
    return {"crash": f"{type(exc).__name__}: {str(exc)[:80]}"}


def parsed(text, repair):
    try:
        found = json_text.parse(text, repair=repair)
    except json_text.NotJsonError as exc:
        return {
            "error": holdable(str(exc)),
            "repairable": list(exc.repairable),
            "complete": exc.complete,
        }
    except InputError as exc:
        return {"error": str(exc), "empty": True}
    except Exception as exc:
        return crash(exc)
    return {"documents": [typed(item) for item in found.documents], "notes": notes(found.notes)}


def checked(text):
    try:
        return notes(json_text.check(text))
    except Exception as exc:
        return crash(exc)


class EveryPlace:
    """Stands for a schema: it says something of every value of a document, and of every
    key, so that check has to place each one. python_test.go has its twin."""

    def check(self, document):
        problems = []
        waiting = [((), document)]
        while waiting:
            path, value = waiting.pop()
            said = json.dumps([holdable(key) if isinstance(key, str) else key for key in path])
            problems.append(Problem(path, False, "error", "value", said))
            problems.append(Problem(path, True, "warning", "key", said))
            if isinstance(value, dict):
                waiting.extend(((*path, key), item) for key, item in reversed(value.items()))
            elif isinstance(value, list):
                waiting.extend(((*path, index), item) for index, item in reversed(list(enumerate(value))))
        return problems


def schema_checked(text):
    try:
        found = json_text.check(text, EveryPlace())
    except Exception:
        return None
    if any(note.rule not in ("value", "key") and note.severity == "error" for note in found):
        return None
    lines = [
        f"{note.line}:{note.column}:{note.severity}:{note.rule}:{holdable(note.message)}\n"
        for note in found
    ]
    return hashlib.sha256("".join(lines).encode()).hexdigest()


def step(key):
    """A key as a step of a path the Go can hold, or None for one it cannot: Python finds
    True as 1 and 2.0 as 2, since a tuple holding one is equal to a tuple holding the
    other."""
    if isinstance(key, str):
        return holdable(key)
    if isinstance(key, float):
        if math.isnan(key) or math.isinf(key) or key != int(key):
            return None
    if -(2**63) <= key < 2**63:
        return int(key)
    return None


def places(text):
    try:
        found = json_text.Places(text)
    except ValueError:
        return {"error": True}
    except Exception as exc:
        return crash(exc)
    entries = []
    for (document, path), (key_at, value_at) in found._found.items():
        steps = [step(key) for key in path]
        if None in steps:
            continue
        entries.append([document, steps, *found._lines.at(key_at), *found._lines.at(value_at)])
    return {"found": entries}


def expanded(text):
    try:
        value, count = json_text.expand([text])
    except Exception as exc:
        return crash(exc)
    return {"value": typed(value), "count": count}


def case(text):
    return {
        "text": text,
        "strict": parsed(text, False),
        "repaired": parsed(text, True),
        "check": checked(text),
        "schema": schema_checked(text),
        "places": places(text),
        "expanded": expanded(text),
    }


# The texts ---------------------------------------------------------------------------------

VALID = [
    '{"a": 1}',
    '{"a": 1, "b": [true, false, null], "c": "x", "d": {}, "e": []}',
    "[]",
    "{}",
    "[ ]",
    "{ }",
    " [ 1 , 2 ] ",
    '{ "a" : 1 , "b" : 2 }',
    "null",
    "true",
    "false",
    '"text"',
    '""',
    "0",
    "-0",
    "-0.0",
    "0.0",
    "1e3",
    "1E3",
    "1e+3",
    "1e-3",
    "1.5e10",
    "-1.25E-2",
    "1e400",
    "-1e400",
    "1e-400",
    "-1e-400",
    "123456789012345678901234567890",
    "-123456789012345678901234567890",
    "9007199254740993",
    "0.1",
    "0.30000000000000004",
    "1.7976931348623157e308",
    "1.7976931348623159e308",
    "4.9e-324",
    "2.4703282292062328e-324",
    "2.4703282292062327e-324",
    "9007199254740992.5",
    "9007199254740993.0",
    "5e-324",
    "123456789012345678901234567890.123456789012345678901234567890e-10",
    "[0, -1, 1.5, -0.25, 1e3, 2E-2, 12345678901234567890, 0.1]",
    '{"a": 1}\n{"a": 2}\n',
    '{\n  "a": 1\n}\n{\n  "a": 2\n}\n',
    '1\n"two"\ntrue\nnull\n',
    "1\r\n2\r\n",
    "1\n\n\n2",
    "[1]\n[2]\n[3]",
    '{"city": "Z\u00fcrich", "e": "\\u00e9", "q": "say \\"hi\\"", "t": "a\\tb", "s": "\\/"}',
    '"\\b\\f\\n\\r\\t\\\\\\/\\""',
    '"\\u0000"',
    '"\\u0041\\u00e9\\u20ac"',
    '"\\ud83d\\ude00"',
    '"\\uD83D\\uDE00"',
    '"\\ud800"',
    '"\\udc00"',
    '"\\ud83d\\u0041"',
    '"\\ud83d\\ud83d\\ude00"',
    '"\\ud800\\ud800"',
    '"\\ud800\\u0000"',
    '"\\ud800x"',
    '"\\ud800\\n"',
    '"\\udbff\\udfff"',
    '"\\ud800\\udc00"',
    '["\\ud800", "\\udfff", "a\\ud800b"]',
    '"\U0001f600 and \u00e9 and \u4e2d"',
    '{"\u00e9": "\U0001f600", "\U0001f600": [1, 2]}',
    '"a\x7fb"',
    '{"a": {"b": {"c": {"d": [1, [2, [3, [4]]]]}}}}',
    '[[[[[[[[[[[[[[[[[[[["deep"]]]]]]]]]]]]]]]]]]]]',
    '{"a": [1, {"b": true}]}\n{"c": 2}',
    '[\n  {},\n  {"id": 1, "x": [[], {"y": {}}]},\n  5\n]\n"top"\n',
    '{"url": "https://example.com/a,b", "say": "True // NaN, \'x\'", "n": -0.5e3}',
    '{"a": "/* not a comment */", "b": "// nor this"}',
    '{"": 1}',
    '{"a": {"x": 1}, "b": {"x": 2}, "c": [{"x": 3}, {"x": 4}], "d": ["x", "x"]}',
    '{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9,"j":10,"k":11,"l":12,"m":13,'
    '"n":14,"o":15,"p":16,"q":17,"r":18,"s":19,"t":20}',
]

DUPLICATES = [
    '{"a": 1, "a": 2}',
    '{\n  "a": 1,\n  "a": 2,\n  "A": 3\n}',
    '{"a": 1, "A": 2}',
    '{"a": 1, "A": 2, "a": 3, "A": 4}',
    '{"A": 1, "a": 2, "A": 3}',
    '{"a": {"a": 1, "a": 2}, "a": 3}',
    '[{"k": 1, "k": 2}, {"k": 1, "K": 2}]',
    '{"a": 1}\n{"a": 2, "a": 3}',
    '{"a": [1], "a": {"b": 2}, "a": "c"}',
    '{"a": {"x": 1}, "a": 5}',
    '{"\\u0061": 1, "a": 2}',
    '{"\\u0041": 1, "a": 2}',
    '{"stra\u00dfe": 1, "STRASSE": 2}',
    '{"stra\u00dfe": 1, "strasse": 2}',
    '{"\u1e9e": 1, "ss": 2, "SS": 3}',
    '{"\u0130": 1, "i\u0307": 2, "i": 3, "I": 4}',
    '{"\u03c3": 1, "\u03c2": 2, "\u03a3": 3}',
    '{"\ufb01": 1, "fi": 2, "FI": 3}',
    '{"\u13a0": 1, "\uab70": 2}',
    '{"\u00c9": 1, "\u00e9": 2}',
    '{"\U00010400": 1, "\U00010428": 2}',
    '{"\u212a": 1, "k": 2, "K": 3}',
    '{"\u017f": 1, "s": 2}',
    '{"\u1f88": 1, "\u1f00\u03b9": 2}',
    '{"\u00b5": 1, "\u03bc": 2}',
    '{"a\\nb": 1, "a\\nb": 2}',
    '{"a\\qb": 1, "a\\qb": 2}',
    '{"a\tb": 1, "a\tb": 2}',
    "{'a': 1, \"a\": 2}",
    "{a: 1, a: 2}",
    "{a: 1, 'A': 2, \"a\": 3}",
    "{1: 1, 1: 2}",
    "{1: 1, 1.0: 2}",
    "{true: 1, True: 2, TRUE: 3}",
    "{'it\\'s': 1, \"it's\": 2}",
    "{'say \"x\"': 1, \"say \\\"x\\\"\": 2}",
    "{'\\q': 1, \"q\": 2}",
    '{"a": 1, "a": 2',
    '{"a": 1, "a": 2}}',
    '[{"a": 1, "a": 2}]]',
    '{"a": 1, /* c */ "a" /* d */ : 2}',
    '{"a": 1, "a" 2}',
    '{"\\ud83d\\ude00": 1, "\U0001f600": 2}',
    '{"x": 1,"X": 2,\n"x": 3}',
    '\ufeff{"a": 1, "a": 2}',
    '\ufeff\n{"a": 1,\n "a": 2}',
]

REPAIRABLE = [
    '{\n  // why\n  "a": 1\n}',
    '{\n  // a line comment\n  "a": 1, /* a block */ "b": 2\n  /* two\n     lines */\n}',
    '{"a": [1, 2,]}',
    '{"a": 1,}',
    "[1, 2, ]",
    "[1,\n2,\n]",
    '{"a":1,\n}',
    '{"a":1 ,}',
    "[1 , ]",
    "[,]",
    "{,}",
    "[1,,]",
    "[1,,2]",
    '{"a": 1,,}',
    "{'a': 1}",
    "['a', 'b']",
    "'text'",
    "''",
    "'it\\'s'",
    "'say \"hi\"'",
    "'a\\\\b'",
    "'tab\\there'",
    "'\\u00e9'",
    "'\\x41'",
    "'\\q'",
    "'\\\n'",
    "'line\nbreak'",
    "['tab\\there', 'quote\\'s', 'unknown \\q', 'slash \\\\ end']",
    '{a: 1, "b": True}',
    "{a: 1}",
    "{a_b$c: 1, $d: 2, _e: 3, f1: 4}",
    "{-a: 1}",
    "{true: 1, false: 2, null: 3}",
    "{True: 1, NaN: 2, Infinity: 3, -Infinity: 4, undefined: 5}",
    "{1: 2}",
    "{1.5: 2}",
    "{a b: 1}",
    "[a]",
    "[a: 1]",
    "[True, False, None, undefined]",
    "True",
    "False",
    "None",
    "undefined",
    "TRUE",
    "nil",
    '{"a": NaN}',
    '{"a": -Infinity}',
    '{"a": Infinity}',
    "NaN",
    "Infinity",
    "-Infinity",
    "[NaN, Infinity, -Infinity]",
    "+Infinity",
    "-NaN",
    '{"a": 1}{"b": 2}',
    '{"a": 1} {"b": 2}',
    "1 2",
    "1 2 3",
    "[1][2]",
    "[1] [2]\n[3] [4]",
    '"a""b"',
    '"a" "b"',
    "true false",
    "true false null",
    "truefalse",
    "1true",
    "1 true",
    "[]{}",
    "{}[]",
    '{"a": 1}\n{"b": 2} {"c": 3}',
    '{"a": [\n1]} 2',
    "1 /* c */ 2",
    "1 // c\n2",
    "1/**/2",
    "[1/**/2]",
    "[1 /* a */, /* b */ 2 /* c */]",
    "/* only a comment */",
    "// only a comment",
    "// c\n1",
    "1 // c",
    "/* c */ 1 /* d */",
    "/* unterminated",
    "/*/",
    "/**/",
    "/***/1",
    "/ 1",
    "1 / 2",
    "//",
    "/",
    '{\n  // a comment\n  name: \'Ana \\\'A\\\' "Analyst"\',  /* block\n  comment */ \'active\': True,\n'
    '  "manager": None, "score": NaN, "floor": -Infinity, "gone": undefined,\n'
    '  "tags": [\'a\', "b",],\n}{"next": false}\n',
    "{\n  // fine\n  'a': 1,\n  b: oops\n}",
    '\ufeff{\n  \'a\': 1, // why\n  "a": 2, "A": 3,\n  "n": NaN,\n  "x": oops\n}',
    "[{},]",
    "{a: 'b', c: [True, None,], /* d */ e: NaN,}",
    "{'a': 'b' 'c'}",
    "{a: 1 b: 2}",
    "{'k': undefined, }{'k': -Infinity}",
    "[1, 2] // done",
    "[1, 2] /* done */ [3]",
    "NaN NaN",
    "NaN\nNaN",
    "[NaN] NaN",
    "1-Infinity",
    "1 -Infinity",
    "-Infinity-Infinity",
    "{a: NaN, b: [Infinity,], 'c': None}",
    "{/**/}",
    "[/**/]",
    "{/* a */ 'x' /* b */ : /* c */ 1 /* d */ , /* e */ }",
    "[1, /* c */ ]",
    "[1 /* c */ , ]",
    "[1, // c\n]",
    "{\"a\": 1, // c\n}",
]

BROKEN = [
    "",
    " ",
    " \n",
    "\t\r\n ",
    "\ufeff",
    "\ufeff  ",
    "\ufeff\ufeff",
    "\ufeff\ufeff1",
    "\u00a0",
    "\u00a0\u2028\u3000",
    "\x0b\x0c\x1c\x1d\x1e\x1f\x85",
    "\u00a01",
    "1\u00a0",
    "1\u00a02",
    "\x0c1",
    "1\x0c",
    "1\x0c2",
    "1\u20282",
    "1\x0b\n2",
    "[\x0b]",
    '{"a"\x0c:1}',
    "[1,\u00a02]",
    "[1,\u00a0]",
    "{a\u00a0: 1}",
    "\ufeff1",
    "1\ufeff",
    "{\ufeff}",
    "{",
    "}",
    "[",
    "]",
    "]]",
    "}{",
    "][",
    "[}",
    "{]",
    "[1}",
    '{"a": 1]',
    '{"a": 1}}',
    "[1]]",
    "[[1]",
    '{"a": {"b": 1}',
    ":",
    ",",
    "[:]",
    "{:}",
    "{:1}",
    '{"a"}',
    '{"a":}',
    '{"a" 1}',
    '{"a":1 "b":2}',
    '{"a":1, "b"}',
    '{"a":1, "b":}',
    '{"a":1, x}',
    '{"a"::1}',
    '{"a":1:2}',
    "[1 2]",
    "[1, x]",
    "[1,",
    "[1",
    '{"a"',
    '{"a":',
    '{"a":1',
    '{"a":1,',
    '{"a": 1}\nnot json\n',
    "not json",
    "oops",
    "x",
    "nul",
    "nullx",
    "nulll",
    "tru",
    "truee",
    "fals",
    "Na",
    "NaNx",
    "NaN1",
    "NaN_",
    "NaN$",
    "[NaNx]",
    "[NaNx, NaN]",
    "[NaN, NaNx]",
    "nullNaN",
    "[nullNaN]",
    "trueInfinity",
    "Infinit",
    "Infinityy",
    "Infinity0",
    "-Infinit",
    "-Infinityx",
    "-I",
    "N",
    "-",
    "--1",
    "-x",
    "- 1",
    "+1",
    ".5",
    "1.",
    "1.e5",
    "1e",
    "1e+",
    "1e+x",
    "1.5.5",
    "01",
    "00",
    "-01",
    "0x10",
    "1_000",
    "1,000",
    "1e5e5",
    "0e0",
    "0.0e-0",
    "1a",
    "1.5abc",
    "\uff11",
    "[\u0661]",
    '"abc',
    '"abc\n"',
    '"a\tb"',
    '"a\nb"',
    '"a\x00b"',
    '"a\x1fb"',
    '"a\\\nb"',
    "\"a\\\n",
    '"\\q"',
    '"\\x41"',
    '"\\U00000041"',
    '"\\ "',
    '"\\',
    '"\\"',
    '"\\\\',
    '"\\u"',
    '"\\u1"',
    '"\\u12"',
    '"\\u123"',
    '"\\u123',
    '"\\u1234',
    '"\\u12345',
    '"\\u00zz"',
    '"\\u 041"',
    '"\\u+041"',
    '"\\ud83d\\"',
    '"\\ud83d\\u"',
    '"\\ud83d\\ude0"',
    '"\\ud83d\\ude00',
    '"\\ud83d\\uzzzz"',
    '"\\ud83d\\ude0z"',
    '"x\\ud800\\udc0',
    '"\\ud800\\udc00',
    '"\\ud800\\udc0"',
    '"\\ud800\\udc"x',
    '"\\ud800\\u00"',
    '"\\ud800\\uzz00"abcdef',
    '"\\ud800\\u00zz"abcdef',
    '"\\ud800\\',
    '"\\ud800\\u0041',
    '"\\ud800\\x"',
    '"\\ud800\\ud800\\udc00"',
    '["\\ud83d\\ude00", "\\ud83d\\ude0"]',
    '{"a": "b\\qc"}',
    '{"a\\qb": 1}',
    '{"a\nb": 1}',
    '["abc\n", 1]',
    "'abc",
    "'abc\n'",
    "['a\nb']",
    "'\\",
    '"',
    "'",
    '"""',
    "'''",
    '"a"b"',
    "{'a': \"b}",
    "@",
    "#",
    "<xml/>",
    "\x00",
    "[\x00]",
    "\u00e9",
    "[\u00e9]",
    "{\u00e9: 1}",
    "\U0001f600",
    "[\U0001f600, 1]",
    '["\U0001f600" 1]',
    '{"\U0001f600\U0001f600": oops}',
    '["\u00e9\u00e9\u00e9", oops]',
    '[\n"\u4e2d\u6587",\n  \u4e2d]',
    "{'\U0001f600': 1, \U0001f600}",
    "/* \U0001f600 */ {'\u00e9': 1,} x",
    "'\U0001f600' '\U0001f600'",
    "{\"a\": 1} \U0001f600",
    "[1, 2",
    "[1, 2,",
    "[1, 2, // c",
    "[1, 2 /* c */",
    "{a: 1",
    "{a: 1,",
    "{a:",
    "{a",
    "{'a'",
    "[True",
    "[NaN",
    "{\"a\": [1, 2, {\"b\": [",
    "]\n]\n]",
    "}\n{",
    "[1]\n]\n[2]",
    "{} }",
    "\n\n  ]",
    "{\"a\": 1}\n}\n",
    "[\n\n",
    "{\n\n",
    "[1,\n\n",
    "x\ny\nz",
    "\n\n\nx",
    "[\n1,\n2,\nx\n]",
]

PLACES = [
    '\ufeff{\n  "a": [1, {"b": true}]\n}\n{"c": 2}',
    '{"a": {"b": {"c": [10, 20, {"d": null}]}}}',
    "[[1, 2], [3, [4, 5]], {}]",
    '{"1": "text key", "a": [true]}',
    "{1: 2, 3: [4]}",
    "{true: 1, false: 2}",
    "{null: 1}",
    '{null: "a", "b": 2}',
    "{1.0: 1, 2.5: 2, 1e300: 3}",
    "{NaN: 1, Infinity: 2}",
    "{12345678901234567890: 1, 9223372036854775807: 2, -9223372036854775808: 3}",
    "{9223372036854775808: 1}",
    "{9.223372036854775807e18: 1}",
    "{1e18: [1]}",
    "{2.5: {\"a\": 1}}",
    '{"a": 1 "b": 2}',
    '{"a" "b"}',
    '{"a": 1, 2}',
    "[1 2 3]",
    '["a": 1]',
    '{"a": [1, 2}',
    '{"a": {"b": 1]}',
    "{'a': 1}",
    "{a: 1}",
    "{/* c */}",
    '{"a": /* c */ 1}',
    '{"a\\qb": 1}',
    '{"a\tb": 1}',
    '{"\\ud800": 1}',
    '{"a": 1}\n[2, 3]\n"x"\n4',
    "1 2 3",
    "[1]]",
    "}",
    '{"a": 1}}',
    '{"a": 1, "a": 2}',
    '{"a": {"x": 1}, "a": 5}',
    '{"a": [1, 2, 3], "a": [4]}',
    '{{"a": 1}}',
    "{[1]: 2}",
    '{"a": }',
    '{"a":: 1}',
    "{-: 1}",
    "{@: 1}",
    "{\ufeff: 1}",
    '{"\u00e9\u00e9": "\U0001f600", "\U0001f600": ["\u00e9", {"\u4e2d": 1}]}',
    '[\n  "\U0001f600\U0001f600", {"k\u00e9y":\n    [1, 2]}\n]',
]

EXPANDABLE = [
    json.dumps({"properties": {"definition": json.dumps({"a": json.dumps([1, 2])})}}),
    json.dumps({"expression": "[concat('a', 'b')]", "inputs": json.dumps({"n": 1})}),
    json.dumps(["  [1, 2]  ", "\n{\"a\": 1}\t", "\u00a0[1]\u2028", "[1] x", "{not json}"]),
    json.dumps(["[NaN]", "[Infinity]", "{\"a\": -Infinity}", "[1, 2,]", "['a']", "[1]\n[2]"]),
    json.dumps(["plain", '"quoted"', "  ", "12", "null", "{", "}", "[", "]", "{]", "[}", ""]),
    json.dumps([json.dumps([json.dumps([json.dumps({"deep": json.dumps([])})])])]),
    json.dumps({"dup": '{"a": 1, "a": 2}', "big": "[" + "1" * 30 + "]"}),
    json.dumps(["\ufeff[1]", "[\ufeff]", '["\\ud800"]', '{"\U0001f600": "[1]"}']),
    json.dumps(["[1e400, -0, -0.0]", "[12345678901234567890, 1E2]"]),
    "[1, 2]",
    " {\"a\": \"[true]\"} ",
    "\u00a0[1]\u00a0",
    "\x1f{}\x1c",
    "[1] ",
    "{}",
    "[]",
    "{}{}",
    "[][]",
    "[1]\n[2]",
    "[NaN]",
    "['a']",
    "[1,]",
    '["[1]", "{\\"a\\": \\"[2]\\"}"]',
]

HAND_PICKED = VALID + DUPLICATES + REPAIRABLE + BROKEN + PLACES + EXPANDABLE

# Generated texts ---------------------------------------------------------------------------

WORDS = [
    "true", "false", "null", "True", "False", "None", "undefined", "NaN", "Infinity",
    "-Infinity", "oops", "a", "b", "A", "key", "Key", "$x", "_y", "nul", "NaNx",
]  # fmt: skip
NUMBERS = [
    "0", "1", "-1", "12", "1.5", "-0.25", "1e3", "2E-2", "-0", "0.0", "01", "1.", ".5", "1e",
    "12345678901234567890", "1e400", "-", "+1", "0x1f", "1e+", "1.0e-10", "5e-324",
]  # fmt: skip
STRINGS = [
    '"a"', '"b"', '"A"', '"key"', '"Key"', '""', '"x y"', '"\u00e9"', '"\U0001f600"',
    '"\\n"', '"\\u00e9"', '"\\ud83d\\ude00"', '"\\ud800"', '"\\q"', '"a\\"b"', '"/*x*/"',
    '"//"', '"a\tb"', "'a'", "'A'", "'it\\'s'", "'say \"x\"'", "'\\q'", "'\u00e9'", "''",
    '"unterminated', "'unterminated", '"[1]"', '"{\\"a\\": 1}"', '"\\u12"', '"\\',
    '"stra\u00dfe"', '"STRASSE"',
]  # fmt: skip
PUNCTUATION = ["{", "}", "[", "]", ":", ",", ",", ":", "{", "}", "[", "]"]
COMMENTS = ["// c\n", "/* c */", "/* c\n d */", "//\U0001f600\n", "/*", "*/", "/", "/**/"]
SPACES = [" ", " ", " ", "\n", "\n", "\t", "\r\n", "  ", "", "", "", "", "\u00a0", "\x0c"]
ODD = ["@", "#", "\ufeff", "\x00", "\u00e9", "\U0001f600", "\\", '"', "'", "-", ".", "+"]
ALPHABET = list('{}[]:,"\'\\/*- \n\ttruefalsnNIiyad0123456789.eE+_$') + [
    "\u00e9", "\U0001f600", "\u00a0", "\x0c", "\r", "\x00", "\ufeff", "\u2028", "\u00df",
]  # fmt: skip


def tokens_text(rng):
    """Tokens of every kind in any order: mostly not JSON, in every way there is."""
    parts = []
    for _ in range(rng.randint(1, 14)):
        pool = rng.choice(
            [PUNCTUATION, PUNCTUATION, PUNCTUATION, WORDS, NUMBERS, STRINGS, STRINGS, COMMENTS, ODD]
        )
        parts.append(rng.choice(pool))
        parts.append(rng.choice(SPACES))
    return "".join(parts)


def value_text(rng, depth, messy):
    """A JSON value, and with ``messy`` one written as people and tools write them."""
    kind = rng.random()
    space = lambda: rng.choice(SPACES) if rng.random() < 0.3 else ""  # noqa: E731
    comment = lambda: rng.choice(COMMENTS[:4]) if messy and rng.random() < 0.08 else ""  # noqa: E731
    if depth > 3 or kind < 0.35:
        pick = rng.random()
        if pick < 0.3:
            return rng.choice(NUMBERS[:9] + NUMBERS[14:16])
        if pick < 0.6:
            return rng.choice(STRINGS[:11] + (STRINGS[18:25] if messy else []))
        if messy and pick < 0.75:
            return rng.choice(WORDS[:10])
        return rng.choice(WORDS[:3])
    if kind < 0.65:
        items = [value_text(rng, depth + 1, messy) for _ in range(rng.randint(0, 4))]
        tail = "," if messy and items and rng.random() < 0.15 else ""
        joined = ("," + space()).join(comment() + item + space() for item in items)
        return "[" + space() + joined + tail + comment() + "]"
    pairs = []
    for _ in range(rng.randint(0, 4)):
        key = rng.choice(STRINGS[:5] + STRINGS[7:9] + STRINGS[31:33])
        if messy and rng.random() < 0.3:
            key = rng.choice(["a", "b", "A", "key", "Key", "'a'", "'A'", "$x", "1", "true", "NaN"])
        pairs.append(comment() + key + space() + ":" + space() + value_text(rng, depth + 1, messy))
    tail = "," if messy and pairs and rng.random() < 0.15 else ""
    return "{" + space() + ("," + space()).join(pairs) + tail + space() + comment() + "}"


def documents_text(rng, messy):
    """Documents one after another, on lines of their own or run together."""
    parts = []
    for _ in range(rng.randint(1, 3)):
        parts.append(value_text(rng, 0, messy))
        parts.append(rng.choice(["\n", "\n", "\n\n", " ", "", "\r\n", "\t"]))
    text = "".join(parts)
    return ("\ufeff" if rng.random() < 0.05 else "") + text


def mutated_text(rng):
    """A document with a few characters dropped, added or changed."""
    chars = list(documents_text(rng, rng.random() < 0.5))
    for _ in range(rng.randint(1, 3)):
        at = rng.randint(0, len(chars))
        change = rng.random()
        if change < 0.35 and chars:
            del chars[min(at, len(chars) - 1)]
        elif change < 0.7:
            chars.insert(at, rng.choice(ALPHABET))
        elif chars:
            chars[min(at, len(chars) - 1)] = rng.choice(ALPHABET)
    return "".join(chars)


def holding_text(rng):
    """A document whose strings hold JSON, some of it holding more."""
    inner = documents_text(rng, rng.random() < 0.3)
    wrapped = json.dumps({"held": inner, "list": [json.dumps([inner]), " [1, 2] ", "[x]"]})
    return wrapped if rng.random() < 0.7 else json.dumps([wrapped, inner])


def generated(count, seed):
    rng = random.Random(seed)
    makers = [
        tokens_text,
        lambda r: documents_text(r, False),
        lambda r: documents_text(r, True),
        lambda r: documents_text(r, True),
        mutated_text,
        mutated_text,
        holding_text,
    ]
    return [makers[index % len(makers)](rng) for index in range(count)]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--count", type=int)
    parser.add_argument("--seed", type=int, default=1)
    chosen = parser.parse_args()
    if chosen.count is None:
        texts = HAND_PICKED + generated(280, chosen.seed)
    else:
        texts = generated(chosen.count, chosen.seed)
    texts = list(dict.fromkeys(texts))
    about = __doc__.split("\n\n")[0].strip()
    json.dump({"about": about, "cases": [case(text) for text in texts]}, sys.stdout)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
