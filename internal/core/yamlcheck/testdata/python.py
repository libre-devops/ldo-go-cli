"""Writes python.json: what the Python ldo's core.yaml_check gives for many texts.

    <ldo-cli>/.venv/bin/python testdata/python.py > testdata/python.json

python_test.go reads the file and holds this package to it. The texts are the hand-picked
ones below and generated ones, which a seed keeps the same from run to run.

    python.py --seed 7 --count 20000 > /tmp/more.json

writes generated ones alone, for a longer comparison: point YAMLCHECK_PYTHON_CASES at the
file and run the package's tests. And

    python.py --real schema.json,document.yaml,more.json ... --broken 20 > /tmp/real.json

writes each schema given with each file after it (YAML, or JSON for core/jsontext's check)
as it is, and each of its documents broken at random and written again as YAML and JSON.

"numbers" is texts made of what numbers are written with, the very ones the Python's own
test makes: for each, what PyYAML itself makes of it written plain and what yaml11_number
does, each "i" and the digits of a whole number, "f" and a float, or null. "more-numbers"
is the same for texts chosen by hand, where the two may differ: yaml11_number says a
number of more digits than Python writes is no number, and PyYAML fails on one or makes
one that cannot be written ("big"). "dates" is texts
and what terraform_date makes of each, or null. "booleans" is texts and terraform_boolean's
true, false or null. "checks" is YAML texts and check's notes for each, every note as
[line, column, severity, rule, message]. "schemas" is schemas, each with its name, and
"texts": each a text, its kind ("yaml", or "json" for json_text.check) and the notes
check gives with the schema.
"""

import argparse
import copy
import json
import math
import random
import sys

import yaml

from libre_devops_helpers.core import json_schema, json_text, yaml_check, yaml_reader, yaml_text
from libre_devops_helpers.core.errors import InputError

# What Python did --------------------------------------------------------------------------


def typed(value):
    if value is None:
        return None
    if isinstance(value, float):
        return "f" + repr(value)
    try:
        return "i" + str(value)
    except ValueError:  # more digits than Python writes
        return "big"


def pyyaml(text):
    """What PyYAML makes of ``text`` as a plain value: a number, or None for anything else.
    The Python's own test holds yaml11_number to this."""
    try:
        value = yaml.safe_load(f"a: {text}\n")["a"]
    except (yaml.YAMLError, ValueError, TypeError):  # 0b_ and the like: PyYAML fails too
        return None
    if isinstance(value, bool) or not isinstance(value, int | float):
        return None
    if isinstance(value, float) and not math.isfinite(value):
        return None  # infinity and NaN are non-finite's, not number-form's
    return value


def number_case(text):
    return [text, typed(pyyaml(text)), typed(yaml_check.yaml11_number(text))]


def written(notes):
    return [[note.line, note.column, note.severity, note.rule, note.message] for note in notes]


def checked(text, schema=None, kind="yaml"):
    if kind == "json":
        return written(json_text.check(text, schema))
    return written(yaml_check.check(text, schema))


# Which texts ------------------------------------------------------------------------------


def number_like(count, rng):
    """Texts made of what numbers are written with, every one different: as the Python's
    test makes them."""
    pieces = list("000111777888_.eE+-:xbo3F")
    found = {"010", "0o17", "1_000", "12:30", "-0x1F", "0b101", "1e3", "0b_", "1:20:30.5"}
    while len(found) < count:
        found.add("".join(rng.choice(pieces) for _ in range(rng.randint(1, 6))))
    return sorted(found)


HAND_NUMBERS = [
    "0", "-0", "+0", "00", "08", "09", "0_7", "0_8", "017", "-017", "+017", "0x", "0x_", "0xFF", "+0xff", "-0X1F", "0b",
    "0b1", "+0b11", "-0b_1_", "0B1", "0o7", "0O7", "1_", "_1", "1__0", "1_000_000", "-1_0", "+1_0", "1:0", "1:00", "1:60",
    "1:59", "1:5:9", "01:30", "0:30", "-1:30", "+1:30", "1:30:", "1::30", "190:20:30", "1_0:30", "1:3_0", "1.", "1.0",
    "-1.0", "+1.0", "-0.0", "0.", ".5", "+.5", "-.5", "._5", ".5_", "1_.5", "1._5", "1.5_", "1.5e3", "1.5e+3", "1.5E-3",
    "1.e+3", "1e+3", "1e3", "1E3", ".5e+3", ".5e3", "1.5e+", "1.5e+999", "-1.5e+999", "1.5e-999", "1:30.5", "1:30.",
    "-1:30.5", "1:30.5e+2", "1:2:3.4", "0:0.5", "0.1", "0.30000000000000004", "123456789.123456789", "1_0.0_1",
    "9007199254740993", "9007199254740993.0", "18446744073709551616", "0x10000000000000000", "0b" + "1" * 70,
    "0" + "7" * 30, "1" + "0" * 30, "1" * 30 + ":59", "9" * 400, "9" * 400 + ".5", "1" + "0" * 4299, "1" + "0" * 4300,
    "9" * 4300, "-" + "9" * 4300, "9" * 4301, "0x" + "f" * 3571, "0x" + "f" * 3572, "0" + "7" * 4761, "0" + "7" * 4762,
    "0b" + "1" * 14285, "1" + "0" * 4298 + ":0", "1" + "0" * 4290 + ":0", "9" * 4301 + ".0", "9" * 5000 + ":30.5",
    "1" * 20 + ":30.5", "59:59:59:59:59:59:59:59:59:59:59:59.9", "7:07:07.070", ".inf", "-.inf", "+.Inf", ".NaN", ".nan",
    "", " ", "a", "1 0", "1,0", "0x1G", "0b12", "true", "null", "~", "1e", "e1", "--1", "++1", "+-1", "1-", "0.0.0", "1..0",
    "0_", "0__", "-_1", "0b_", "0x_f", "0_x1", "+", "-", ".", "_", ":", "1:", ":1", "0:0", "1:01:1", "1:099",
]  # fmt: skip

# What Terraform 1.16.1's yamldecode gave for each, written plain; None where it kept the
# text as it was. From the Python's test.
TERRAFORM_DATES = [
    ("2026-09-24", "2026-09-24T00:00:00Z"),
    ("2026-9-4", "2026-09-04T00:00:00Z"),
    ("2026-09-24T10:00:00.5+01:00", "2026-09-24T10:00:00+01:00"),
    ("2026-09-24 10:00:00", "2026-09-24T10:00:00Z"),
    ("2026-09-24  1:2:3", "2026-09-24T01:02:03Z"),
    ("2026-09-24t10:00:00+00:60", "2026-09-24T10:00:00+01:00"),
    ("2026-09-24T10:00:00,5Z", "2026-09-24T10:00:00Z"),
    ("2026-09-24T10:00:00-00:00", "2026-09-24T10:00:00Z"),
    ("2026-09-24T10:00:00+24:00", "2026-09-24T10:00:00+24:00"),
    ("2024-02-29", "2024-02-29T00:00:00Z"),
    ("0000-02-29", "0000-02-29T00:00:00Z"),
    ("2026-02-30", None),
    ("1900-02-29", None),
    ("2026-04-31", None),
    ("2026-13-01", None),
    ("2026-09-24T24:00:00Z", None),
    ("2026-09-24T10:60:00Z", None),
    ("2026-09-24T10:00:00+25:00", None),
    ("2026-09-24T10:00:00+00:61", None),
    ("2026-09-24T10:00:00+01", None),
    ("2026-09-24T10:00:00", None),
    ("2026-09-24 10:00:00 +01:00", None),
    ("2026-09-24T10:00:00.Z", None),
    ("26-09-24", None),
]

HAND_DATES = [
    "2026-09-24T10:00:00Z", "2026-09-24T10:00:00z", "2026-09-24T1:2:3Z", "2026-09-24T10:00:00.123456789Z",
    "2026-09-24T10:00:00+00:00", "2026-09-24T10:00:00-01:30", "2026-09-24T10:00:00+23:59", "2026-09-24T10:00:00+24:60",
    "2026-09-24T10:00:00-24:00", "2026-09-24T10:00:00+0100", "2026-09-24T10:00:00 Z", "2026-09-24 10:00:00Z",
    "2026-09-24\t10:00:00", "2026-09-24   10:00:00.5", "2026-09-24 10:00:00,25", "2026-09-24 10:00", "2026-09-24T10:00",
    "2026-09-24T10", "2026-00-10", "2026-10-00", "2026-1-1", "2026-12-31", "2026-11-31", "2026-06-31", "2026-09-31",
    "2026-01-32", "2000-02-29", "2100-02-29", "2400-02-29", "2023-02-29", "9999-12-31", "0001-01-01", "0000-00-00",
    "2026-09-24T23:59:59Z", "2026-09-24T23:59:60Z", "2026-09-24T00:00:00Z", "2026-9-24", "2026-09-4", "2026-099-24",
    "20260-09-24", "2026-09-24 ", " 2026-09-24", "2026-09-24T", "2026/09/24", "2026-09-24T10:00:00.5", "2026-09-24 1:2:3.",
    "2026-09-24T10:00:00+1:00", "2026-09-24t1:2:3,999+09:30", "", "date", "２０２６-09-24", "2026-09-24T10:00:00+٠١:00",
    "2026-09-24\n", "2026-09-24T10:00:00Z\n",
]  # fmt: skip

BOOLEANS = ["y", "Y", "yes", "Yes", "YES", "on", "On", "ON", "n", "N", "no", "No", "NO", "off", "Off", "OFF", "true",
            "True", "TRUE", "false", "False", "FALSE", "yEs", "oN", "nO", "oFf", "yES", "nope", "", "0", "1", " yes", "yes ",
            "~", "null", "o", "of", "onn", "ye", "Yes\n", "ｙ"]  # fmt: skip

HAND_CHECKS = [
    "", "\n", "# only a comment\n", "---\n", "a: 1\nb: on\na: 2\n", "a: !!str yes\nb: 'on'\nc: \"2026-09-24\"\nd: !!float 010\n",
    "name: on\n---\nkind: x\n", "on: 1\nyes: 2\n", "- y\n- n\n- Yes\n- OFF\n", "{on: off, yes: [no, y]}\n", "[on, off]\n",
    "when: 2026-09-24\n", "2026-09-24: x\n", "when: 2026-09-24T10:00:00Z\n", "when: 2026-09-24T10:00:00.5+01:00\n",
    "when: 2026-9-4\n", "when: 2026-09-24 10:00:00\n", "when: 2026-09-24T10:00:00\n", "when: 2026-09-24 10:00:00 +01:00\n",
    "when: 2026-02-30\n", "2026-09-24 10:00:00: x\n", "a: .inf\nb: -.Inf\nc: .NaN\nd: +.INF\n", ".inf: 1\n.nan: 2\n",
    "a: 010\nb: 0o17\nc: 1_000\nd: 12:30\ne: -0x1F\nf: 0b101\ng: 1e3\nh: 0b_\ni: 1:20:30.5\n", "010: a\n12:30: b\n",
    "a: 1\nb: 1.5\nc: -3\nd: 0x1F\ne: 0o17\nf: 1e3\ng: 1.5e3\nh: .5\ni: +1\nj: 0\n", "a: 1.0\nb: 1.\nc: 1e+3\nd: 1.5e+3\n",
    "a: 9007199254740993\nb: 0x10000000000000000\nc: 1e400\nd: -1e400\ne: 1.5e+999\n", "a: +.5\nb: -.5\nc: 0.\nd: -0\ne: -0.0\n",
    "a: 08\nb: 09\nc: 00\nd: 0_7\ne: 0b12\nf: 0xG\n", "a: 1:60\nb: 1:59\nc: 01:30\nd: 190:20:30\ne: 1:30.5\n",
    "a: yes # a comment\nb: no\n", "a:\n  - on\n  - b: off\n    c: [y, n]\n", "? on\n: off\n", "? [on, off]\n: 1\n",
    "a: &x on\nb: *x\n", "&k on: 1\n", "a: |\n  on\n  2026-09-24\nb: >\n  off\n", "a: 'on'\nb: \"off\"\n", "a: !!bool on\n",
    "a: !custom 010\n", "a: on\n---\nb: off\n...\n---\n- yes\n", "a: [on\n", "a: 1\n b: 2\n", "a: on\n\tb: 1\n", "a: {on: }\n",
    "a: on\nb: [1, 2\n", "key: value: more\n", "- a\nb: 1\n", "a: @x\n", "a: `x`\n", "%YAML 1.3\n---\na: on\n",
    "a: !!int on\n", "a: !!float x\n", "a: *nowhere\n", "a: \"unclosed\n", "\ufeffa: on\n", "a: on\r\nb: off\r\n",
    "é: on\nkey é: 2026-09-24\n", "a:   on   \n", "a: On\nb: oN\nc: TRUE\nd: True\n", "<<: {a: on}\nb: off\n",
    "a: &x {on: 1}\nb: {<<: *x, off: 2}\n", "a: 1\na: on\nyes: 1\nyes: 2\n", "- 2026-09-24\n- 12:30\n- .inf\n- yes\n",
    "a: ~\nb: null\nc: true\nd: false\ne:\n", "a: 1" + "0" * 4300 + "\n", "a: 0x" + "f" * 4000 + "\n", "a: 0b" + "1" * 15000 + "\n",
    "a: 0" + "7" * 5000 + "\n", "a: " + "9" * 4300 + "\nb: on\n", "a: 1" + "0" * 4298 + ":0\n", "a: 1_" + "0" * 4300 + "\n",
    "a: 1.0\nb: 1_0.0\nc: 1_0\nd: 0x_1\ne: +0x1\nf: -0b1\ng: 0b1\nh: 1_0:30\n", "on\n", "2026-09-24\n", "010\n", ".nan\n",
    "- on: 2026-09-24\n  010: .inf\n", "a: -\nb: +\nc: .\nd: _\ne: ':'\n", "a: 1 0\nb: 1,0\nc: 1e\nd: e1\n",
]  # fmt: skip

SCALARS = (
    BOOLEANS[:26]
    + ["2026-09-24", "2026-9-4", "2026-09-24T10:00:00Z", "2026-09-24T10:00:00.5+01:00", "2026-09-24 10:00:00", "2026-02-30",
       "2026-09-24T10:00:00", "2026-09-24t1:2:3Z", "2026-09-24T10:00:00+00:60", "2024-02-29", "1900-02-29", "26-09-24",
       "2026-09-24 10:00:00 +01:00", "2026-09-24  1:2:3", "2026-13-01"]
    + [".inf", "-.inf", "+.Inf", ".INF", ".nan", ".NaN", ".NAN", "-.nan", ".Nan", ".iNF", "inf", "nan"]
    + ["010", "0o17", "1_000", "12:30", "-0x1F", "0b101", "1e3", "0b_", "1:20:30.5", "0x1F", "08", "1.", "1.0", ".5", "+.5",
       "1e+3", "1.5e3", "0", "-0", "-0.0", "1", "-3", "+7", "007", "0_7", "1_0.5", "190:20:30", "1:60", "0x_1", "+0b1",
       "9007199254740993", "1e400", "0.1", "1__0", "0b12", "0xG", "1:2:3", "0:30", "1.5e+999", "00", "0.", "1_", "_1"]
    + ["text", "a b", "null", "~", "x", "é", "none", "a-b", "a.b", "v1.2.3", "1.2.3", "10%", "-", "1 000", "#x"[1:], "a#b"]
)  # fmt: skip


class Texts:
    """YAML made at random, with plain values of every kind in every place."""

    def __init__(self, rng):
        self.rng = rng

    def scalar(self):
        rng = self.rng
        roll = rng.random()
        if roll < 0.75:
            return rng.choice(SCALARS)
        if roll < 0.87:
            pieces = list("000111777888_.eE+-:xbo3F")
            return "".join(rng.choice(pieces) for _ in range(rng.randint(1, 6))) or "0"
        if roll < 0.94:
            return self.date()
        return rng.choice(["'{}'", '"{}"', "!!str {}", "&a {}", "!x {}"]).format(rng.choice(SCALARS))

    def date(self):
        rng = self.rng
        date = f"{rng.choice(['2026', '2024', '1900', '0000', '26'])}-{rng.choice(['09', '9', '02', '13', '00', '2'])}"
        date += f"-{rng.choice(['24', '4', '29', '30', '31', '00', '32'])}"
        if rng.random() < 0.6:
            date += rng.choice(["T", "t", " ", "  ", "\t"])
            date += f"{rng.choice(['10', '1', '24', '00'])}:{rng.choice(['00', '2', '60', '59'])}"
            date += f":{rng.choice(['00', '3', '60', '59'])}"
            date += rng.choice(["", "", ".5", ",5", ".", ".123456789"])
            date += rng.choice(["", "Z", "z", "+01:00", "-00:00", "+24:00", "+25:00", "+00:60", "+00:61", "+01", " +01:00",
                                " Z", "+1:00", "-23:59"])  # fmt: skip
        return date

    def key(self):
        roll = self.rng.random()
        if roll < 0.55:
            return self.rng.choice(["a", "b", "c", "name", "kind", "é", "x y"])
        return self.scalar()

    def flow(self, depth):
        rng = self.rng
        roll = rng.random()
        if depth > 1 or roll < 0.5:
            return self.scalar()
        if roll < 0.75:
            return "[" + ", ".join(self.flow(depth + 1) for _ in range(rng.randint(0, 3))) + "]"
        return "{" + ", ".join(f"{self.key()}: {self.flow(depth + 1)}" for _ in range(rng.randint(0, 3))) + "}"

    def block(self, depth, pad):
        """Lines for a map or a list at ``pad``."""
        rng = self.rng
        lines = []
        as_list = rng.random() < 0.3
        for _ in range(rng.randint(1, 4)):
            lead = pad + ("- " if as_list else f"{self.key()}: ")
            roll = rng.random()
            if roll < 0.55 or depth > 1:
                lines.append(lead + self.scalar() + rng.choice(["", "", "", "  # note", " "]))
            elif roll < 0.75:
                lines.append(lead + self.flow(0))
            elif as_list and roll < 0.85:
                inner = self.block(depth + 1, pad + "  ")
                lines.append(pad + "- " + inner[0].lstrip())
                lines += inner[1:]
            else:
                lines.append(lead.rstrip())
                lines += self.block(depth + 1, pad + "  ")
        return lines

    def one(self):
        rng = self.rng
        documents = ["\n".join(self.block(0, "")) for _ in range(rng.choice([1, 1, 1, 1, 2, 3]))]
        text = "\n---\n".join(documents) + "\n"
        if rng.random() < 0.08:  # something to stop the reader
            spoil = rng.choice(["\t", " [", "}", ": :", "\n  x", "'", '"', " *n", "!!int x", "%"])
            at = rng.randrange(len(text))
            text = text[:at] + spoil + text[at:]
        return text


SCHEMAS = [
    '{"required": ["name"]}',
    '{"type": "object", "required": ["name", "kind"], "additionalProperties": false, "properties": {"name": {"type":'
    ' "string", "minLength": 2}, "kind": {"enum": ["a", "b", "on"]}, "a": {"type": "boolean"}, "b": {"type": ["integer",'
    ' "null"], "minimum": 1}, "c": {"type": "array", "items": {"type": "string", "pattern": "^[a-z]+$"}, "uniqueItems":'
    ' true, "maxItems": 2}, "é": {"deprecated": true}, "x y": {"const": "on"}}}',
    '{"type": ["array", "object"], "items": {"type": "object", "properties": {"on": {"type": "string"}}, "required":'
    ' ["on"]}, "patternProperties": {"^[0-9]": {"type": "number"}}, "minProperties": 2}',
    '{"anyOf": [{"type": "string"}, {"type": "object", "properties": {"a": {"not": {"type": "string"}}}}], "oneOf":'
    ' [{"required": ["a"]}, {"required": ["b"]}]}',
    "false",
    '{"type": "nope"}',
    '{"properties": {"min": {"minimum": 1}, "max": {"maximum": 1}, "xmin": {"exclusiveMinimum": 1}, "xmax":'
    ' {"exclusiveMaximum": 1}, "mult": {"multipleOf": 2}, "const": {"const": 1}, "enum": {"enum": [1, 2.5]}, "int":'
    ' {"type": "integer"}, "num": {"type": "number"}, "text": {"type": "string"}, "uniq": {"uniqueItems": true}, "big":'
    ' {"minimum": 9007199254740993, "exclusiveMaximum": 9007199254740994.0}, "ten": {"enum": [10.0]}}}',
]

SCHEMA_TEXTS = [
    "name: on\n---\nkind: x\n", "name: ab\nkind: a\n", "name: a\nkind: c\nz: 1\n", "{}\n", "", "- on: x\n- off: y\n",
    "a: [1\n", "name: ab\nkind: a\na: yes\nb: 0\nc: [a, a, B]\né: 1\nx y: off\n", "a: x\n", "a: 1\nb: 2\n", "x\n",
    "kind: on\nname: &n abc\nc:\n  - *n\n  - 010\n", "010: x\n2026-09-24: 1.5\n", "name: ab\nkind: a\n---\n---\n- 1\n",
    "<<: {name: ab}\nkind: b\nb: ~\n", "name: ab\nname: cd\nkind: a\n",
    "min: .nan\nmax: .nan\nxmin: .nan\nxmax: .nan\nmult: .nan\nconst: .nan\nenum: .nan\nint: .nan\nnum: .nan\ntext: .nan\n"
    "uniq: [.nan, .nan, .inf, .inf, -.inf, 1, 1.0]\nbig: .nan\nten: .nan\n",
    "min: .inf\nmax: .inf\nxmin: .inf\nxmax: .inf\nmult: .inf\nconst: .inf\nenum: .inf\nint: .inf\nnum: .inf\ntext: .inf\n"
    "uniq: [.inf, 1e400, 2, 2.0]\nbig: .inf\nten: .inf\n",
    "min: -.inf\nmax: -.inf\nxmin: -.inf\nxmax: -.inf\nmult: -.inf\nconst: -.inf\nenum: -.inf\nint: -.inf\nnum: -.inf\n"
    "uniq: [-.inf, -1e400]\nbig: -.inf\nten: -.inf\n",
    "min: 1\nmax: 1.0\nxmin: 1\nxmax: 1.0\nmult: 4.0\nconst: 1.0\nenum: 2.5\nint: 3.0\nnum: 3\nuniq: [1, 1.0]\n"
    "big: 9007199254740992\nten: 10\n",
    "min: 0.5\nmax: 1.5\nxmin: 1.5\nxmax: 0.5\nmult: 3.0\nconst: true\nenum: 2\nint: 3.5\nnum: '3'\n"
    "uniq: [true, 1, '1', 1.5]\nbig: 9007199254740993\nten: 10.5\n",
    "big: 9007199254740994\nmult: 123456789012345678901234567890\nint: 1e30\nten: 1e1\n",
    "big: 9007199254740992.0\nmult: 123456789012345678901234567891\nint: -0.0\nmin: 1e400\nmax: 12345678901234567890\n",
    "big: 9007199254740994.0\nmult: 1e22\nconst: 1e0\nenum: 25e-1\n",
]  # fmt: skip

JSON_TEXTS = [
    '{"name": "ab", "kind": "a"}', '{"name": "a", "kind": "c", "z": 1}', "{}", "", "[1", '{"name": "ab",\n "kind": "a",\n'
    ' "a": "yes",\n "b": 0,\n "c": ["a", "a", "B"],\n "é": 1,\n "x y": "off"}\n', '[{"on": 1}, {"off": "y"}]',
    '{"a": 1, "a": "x"}', '{"name": "ab", "kind": "a"}\n{"kind": "b"}\n', '"x"', "{'name': 'ab',}",
]  # fmt: skip


def schema_case(text, name, texts):
    case = {"schema": text, "name": name}
    try:
        schema = json_schema.Schema.from_text(text, name)
    except InputError as exc:
        case["refused"] = str(exc)
        return case
    case["texts"] = [[each, kind, checked(each, schema, kind)] for each, kind in texts]
    return case


# Real schemas and files -------------------------------------------------------------------

JUNK = [None, True, False, 0, 1, 1.5, -3, 10.0, 2**70, "", "x", "PT1H", "high", "T1234", "T12", [], {}, ["a"], {"a": 1},
        "Http", "http", "on", "none", "é", "a\nb", "2026-09-24", {"type": "Http"}, [1, 1], "010", "String", 3, -1, 1e30,
        "medium", "Medium", "enabled", "yes", "12:30", ".inf"]  # fmt: skip


def paths(value, path=()):
    yield path
    if isinstance(value, dict):
        for key, item in value.items():
            yield from paths(item, (*path, key))
    elif isinstance(value, list):
        for number, item in enumerate(value):
            yield from paths(item, (*path, number))


def broken(document, rng):
    """``document`` with one to three of its values changed, dropped, added to or misnamed."""
    document = copy.deepcopy(document)
    for _ in range(rng.randint(1, 3)):
        found = [path for path in paths(document) if path]
        if not found:
            return copy.deepcopy(rng.choice(JUNK))
        path = rng.choice(found)
        parent = document
        for step in path[:-1]:
            parent = parent[step]
        last = path[-1]
        junk, roll = copy.deepcopy(rng.choice(JUNK)), rng.random()
        if roll < 0.2 and isinstance(parent, dict):
            del parent[last]
        elif roll < 0.4 and isinstance(parent, dict):
            parent[rng.choice(["extra", f"{last}s", last.upper(), last.lower(), last[:-1] or "k"])] = junk
        elif roll < 0.5 and isinstance(parent, list):
            parent.append(junk)
        elif roll < 0.55 and isinstance(parent, list):
            parent.append(copy.deepcopy(parent[0]))
        elif roll < 0.62 and isinstance(parent[last], str):
            text = parent[last]
            parent[last] = rng.choice([text.upper(), text.lower(), text[:-1], text + "x", text.swapcase(), text[1:]])
        else:
            parent[last] = junk
    return document


def real_case(given, rng, count):
    schema_path, *file_paths = given.split(",")
    with open(schema_path, encoding="utf-8") as handle:
        schema_text = handle.read()
    texts = []
    for path in file_paths:
        with open(path, encoding="utf-8") as handle:
            text = handle.read()
        is_json = path.endswith((".json", ".jsonl"))
        texts.append((text, "json" if is_json else "yaml"))
        try:
            documents = (json_text if is_json else yaml_reader).parse(text).documents
        except (InputError, ValueError):
            continue
        for document in documents:
            for _ in range(count):
                changed = broken(document, rng)
                try:
                    texts.append((json.dumps(changed, indent=2, ensure_ascii=False, allow_nan=False), "json"))
                    texts.append((yaml_text.dumps(changed), "yaml"))
                except (ValueError, TypeError):  # .nan and .inf, and what JSON cannot hold
                    continue
    return schema_case(schema_text, schema_path.rsplit("/", 1)[-1], texts)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--seed", type=int)
    parser.add_argument("--count", type=int, default=380)
    parser.add_argument("--real", nargs="*", default=[])
    parser.add_argument("--broken", type=int, default=20)
    args = parser.parse_args()
    hand = args.seed is None and not args.real
    rng = random.Random(7 if args.seed is None else args.seed)
    if args.real:
        found = {"schemas": [real_case(given, rng, args.broken) for given in args.real]}
    else:
        made = Texts(rng)
        numbers = number_like(3000 if hand else args.count, rng)
        dates = ([text for text, _expected in TERRAFORM_DATES] + HAND_DATES if hand else []) + [
            made.date() for _ in range(args.count)
        ]
        texts = (HAND_CHECKS if hand else []) + [made.one() for _ in range(args.count)]
        with_schema = [(text, "yaml") for text in (SCHEMA_TEXTS if hand else []) + texts[-args.count // 6 :]]
        with_schema += [(text, "json") for text in JSON_TEXTS]
        found = {
            "numbers": [number_case(text) for text in numbers],
            "more-numbers": [number_case(text) for text in (HAND_NUMBERS if hand else [])],
            "dates": [[text, yaml_check.terraform_date(text)] for text in sorted(set(dates))],
            "booleans": [[text, yaml_check.terraform_boolean(text)] for text in BOOLEANS + SCALARS],
            "checks": [[text, checked(text)] for text in texts],
            "schemas": [schema_case(text, f"s{number}.json", with_schema) for number, text in enumerate(SCHEMAS)],
        }
    json.dump(found, sys.stdout, ensure_ascii=True, separators=(",", ":"))
    sys.stdout.write("\n")


main()
