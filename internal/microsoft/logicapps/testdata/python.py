"""Writes testdata/python: what the Python ldo's Logic Apps package gives for many inputs.

    <ldo-cli>/.venv/bin/python testdata/python.py testdata/python

python_test.go reads every file there and holds this package to it: the expression reader,
the evaluator's functions, timestamps, the simulator, the action checks and the blanking
of template tokens, each compared in full. The inputs are the hand-picked ones below and
generated ones, which a seed keeps the same from run to run.

    python.py /tmp/more --scale 8 [--seed 7] [--corpus DIR]

writes many more of each, for a longer comparison (and other ones, with another seed):
point LOGICAPPS_PYTHON_CASES at the directory and run the package's tests. With --corpus,
every *.json definition in DIR is simulated and checked too (with DIR/trigger.json as its
trigger and DIR/mocks/read.json as the result of its actions Read and Call, where the
files are there).

One JSON object a line, its "kind" saying which part it is for:

    read             a string value: "is" (is_expression), "problems" as [severity, rule,
                     message], "segments" as {"parts": [[is an expression, text]]} and
                     "parse" as {"tree"}, the tree written L(repr) for a literal,
                     C(name;arguments) for a call and I(base;key;safe) for an index
    state            the state an evaluator reads from, for the cases after it in the
                     file that name it: trigger, parameters, results, variables, items
                     (each [loop, item]), iterations, scopes, now and workflow_name
    call             Evaluator.call(name, args), against the "state" named when one is
    value, condition Evaluator.value or .condition of each of "raws" in turn, by one
                     evaluator, against the "state" named when one is
    as_text          as_text(value)
    timestamp_*      parse_timestamp, format_timestamp, shift and start_of
    simulate         simulate() of the definition "text" (named "name" when it names
                     itself nothing) with "trigger", "parameters", "mocks" and "now", as
                     {"workflow", "status", "steps": [action, type, status, inputs,
                     outputs]}, and parameter_values() of it
    actions          action_checks.problems() of "actions" (or of the actions of the
                     definition "text") as [severity, rule, message, path, key], and
                     action_nodes() as [name, path, parents, keys, sorted siblings]
    tokensafe        token_safe_json(text), plain and with same_length
    parse            parse(text, default_name=name): its shape and name, json.dumps() of
                     its definition and of its parameter values (null for none), and
                     "compact", the definition as a request or a command's JSON would
                     write it, where that is plain enough to compare
    check            check() of parse(text, default_name=name) with "supplied",
                     "connections" and "callback", and with Logic Apps' schema when
                     "schema" is true: every finding as [workflow, severity, rule,
                     message, source, line, column], in order. "python_stops" marks a
                     case the Python stops on with that exception while it places the
                     findings (a template token across lines that leaves a bracket with
                     nothing to close): what is wanted then is what it gives with nothing
                     placed, which is what the Go does
    compare          compare() of two texts, with the parameter values when "values":
                     [path, change, json.dumps(reference), json.dumps(difference)]
    defaults         with_parameter_defaults(): the definition as json.dumps(indent=2)
                     writes it, and how many were added
    tables           parameter_status(), connections_of() and connection_references()
                     of a text, each record as a list of its fields

A value the Python gives is written {"repr": repr(value), "json": json.dumps(value)}, so
that 1, 1.0 and True are told apart and so is the order of an object's keys, with
"repr_error" or "json_error" where Python cannot write it. Where the Python raises, the
part is {"error": {"class", "message"}} with the "hint", "action" and "position" the
exception carries. "surrogate" marks a result holding half a surrogate pair, which a Go
string cannot hold: the Go is run on it and not compared.
"""

from __future__ import annotations

import argparse
import calendar
import json
import math
import random
import re
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from libre_devops_helpers.microsoft.logicapps import (
    action_checks,
    check,
    compare,
    connection_references,
    connections_of,
    expressions,
    parameter_status,
    simulate,
    timestamps,
    wdl,
    with_parameter_defaults,
)
from libre_devops_helpers.microsoft.logicapps import checks as checks_module
from libre_devops_helpers.microsoft.logicapps import parse as parse_document
from libre_devops_helpers.microsoft.logicapps.document import action_nodes, token_safe_json
from libre_devops_helpers.microsoft.logicapps.evaluation import Evaluator, as_text
from libre_devops_helpers.microsoft.logicapps.expressions import Call, ExpressionError, Literal
from libre_devops_helpers.microsoft.logicapps.simulate import parameter_values

ARGUMENTS = argparse.ArgumentParser()
ARGUMENTS.add_argument("out", type=Path)
ARGUMENTS.add_argument("--scale", type=int, default=1)
ARGUMENTS.add_argument("--seed", type=int, default=20260131)
ARGUMENTS.add_argument("--corpus", type=Path)
OPTIONS = ARGUMENTS.parse_args()
OUT: Path = OPTIONS.out
SCALE: int = OPTIONS.scale
MORE = SCALE > 1
RNG = random.Random(OPTIONS.seed)

# What Python did --------------------------------------------------------------------------

# Half a surrogate pair as repr() writes it: \ud83d after an even number of backslashes.
ESCAPED_SURROGATE = re.compile(r"(?<!\\)(?:\\\\)*\\ud[89a-f][0-9a-f]{2}")


def fault(exc: BaseException) -> dict[str, Any]:
    found: dict[str, Any] = {"class": type(exc).__name__, "message": str(exc)}
    if getattr(exc, "hint", None) is not None:
        found["hint"] = exc.hint  # type: ignore[attr-defined]
    if getattr(exc, "action", None) is not None:
        found["action"] = exc.action  # type: ignore[attr-defined]
    if isinstance(exc, ExpressionError):
        found["position"] = exc.position
    if ESCAPED_SURROGATE.search(found["message"]):
        found["surrogate"] = True
    return found


def shown(value: Any) -> dict[str, Any]:
    out: dict[str, Any] = {}
    try:
        out["repr"] = repr(value)
    except Exception as exc:
        out["repr_error"] = fault(exc)
    try:
        out["json"] = json.dumps(value)
    except Exception as exc:
        out["json_error"] = fault(exc)
    if ESCAPED_SURROGATE.search(out.get("repr", "")):
        out["surrogate"] = True
    return out


def attempt(run: Any) -> dict[str, Any]:
    try:
        return run()
    except Exception as exc:
        return {"error": fault(exc)}


def copy(value: Any) -> Any:
    """``value`` as JSON reads it back: what the Go is given, so what the Python is too."""
    return json.loads(json.dumps(value))


class Writer:
    def __init__(self, name: str) -> None:
        self.path = OUT / f"{name}.jsonl"
        self.file = self.path.open("w", encoding="utf-8")
        self.count = 0
        self.stated = False  # the state the cases name is written once, before the first that does
        self.seen: set[str] = set()

    def add(self, case: dict[str, Any]) -> None:
        if case.get("state") == "full" and not self.stated:
            self.stated = True
            self.add({"kind": "state", "name": "full", "state": STATE})
        line = json.dumps(case, allow_nan=False)
        if line in self.seen:
            return
        self.seen.add(line)
        self.file.write(line + "\n")
        self.count += 1

    def close(self) -> None:
        self.file.close()
        print(f"{self.path}: {self.count} cases, {self.path.stat().st_size} bytes")


def some(pool: list[Any], count: int) -> list[Any]:
    """All of ``pool`` in a longer run, and ``count`` of it picked by the seed otherwise."""
    return pool if MORE or count >= len(pool) else RNG.sample(pool, count)


# Expressions ------------------------------------------------------------------------------


def tree(node: Any) -> str:
    if isinstance(node, Literal):
        return f"L({node.value!r})"
    if isinstance(node, Call):
        return f"C({node.name};{','.join(tree(argument) for argument in node.arguments)})"
    return f"I({tree(node.base)};{tree(node.key)};{node.safe})"


def read_case(text: str) -> dict[str, Any]:
    case: dict[str, Any] = {"kind": "read", "text": text, "is": expressions.is_expression(text)}
    case["problems"] = [[p.severity, p.rule, p.message] for p in expressions.problems(text)]
    case["segments"] = attempt(lambda: {"parts": [[a, b] for a, b in expressions.segments(text)]})
    case["parse"] = attempt(lambda: {"tree": tree(expressions.parse(text))})
    return case


VALID = [
    "body('Read')?['value'][0].id",
    "concat('a', 'it''s', string(1), null, true, false)",
    "add(-1, .5, 2.25)",
    "if(equals(triggerBody()?['count'], 1), 'one', 'many')",
    "item()?.name?['x'].y[0]?[1]",
    "variables('rows')[add(1, 2)]?[concat('a', 'b')]",
    " utcNow( 'yyyy' ) ",
    "toUpper(body(first(variables('names'))))?[string(1)]",
    "coalesce(TFTPL_TOKEN, x_TFTPL_TOKEN, 'TFTPL_TOKEN')",
    "createArray(1, 2.5, -3, -.5, 'x', createArray())",
    "decodeBase64(parse('a'))",
    "actionBody('x')['a']['b']",
    "json('{\"a\": [1, 2]}')",
    "formatDateTime(utcNow(), 'yyyy-MM-ddTHH:mm:ss')",
]
ATOMS = [
    "'a'", "''", "'it''s'", "'", "'}'", "'{'", "1", "-1", ".5", "1.5", "1.", "-", "--1", "007", "1e3",
    "name", "true", "null", "false", "True", "TFTPL_TOKEN", "x_TFTPL_TOKEN9", "(", ")", ",", "[", "]",
    "?[", "?.", ".", "?", "{", "}", "@", " ", "\t", "\n", "\u00a0", "\u00e9", "\u0661\u0662", "x_y", "_a",
    "9a", "concat", "body", "item", "\u2003", "\x1f", "\U0001f600", "+", "*", '"', "\\", "''''", "#",
]
WRAPS = [
    "@{}", "@{{}}", "x @{{{}}} y", "@@{}", "@@{{{}}}", "a@@{{b}}@{{{}}}", "@{{{}}} @{{{}", "x @{{{}",
    "{}", "@ {}", "@{{ {} }}@{{{}}}", "mail soc@corp.example {}", "@{{'}}'}}{}", "@{{'{}", "@",
    "@{{", "@{{}}", "@@", "@@@{}", "x@{{{}}}@{{{}}}", "@{{{}}}}}", "\u00e9 @{{{}}} \U0001f600",
]


def misspelt(name: str) -> list[str]:
    found = [name.lower(), name.upper(), name.swapcase(), name + "s", name[:-1], name[1:], "x" + name]
    if len(name) > 3:
        middle = len(name) // 2
        found.append(name[:middle] + name[middle + 1 :])
        found.append(name[:middle] + name[middle + 1] + name[middle] + name[middle + 2 :])
        found.append(name[:middle] + "z" + name[middle:])
    return found


def expression_cases(out: Writer) -> None:
    texts: list[str] = []
    for name in expressions.FUNCTIONS:
        texts.append(f"@{name}()")
        texts += [f"@{other}()" for other in some(misspelt(name), 1)]
    names = list(expressions.FUNCTIONS)
    for _ in range(30 * SCALE):
        name = RNG.choice(names)
        texts.append(f"@{{{RNG.choice(misspelt(name))}({RNG.choice(misspelt(RNG.choice(names)))}())}}")
    for valid in VALID:
        texts += [wrap.replace("{}", valid) for wrap in some(WRAPS, 4)]
        for cut in range(0, len(valid) + 1, 1 if MORE else 5):
            texts.append("@" + valid[:cut])
            texts.append("@{" + valid[:cut] + "}")
            if MORE:
                texts.append("@" + valid[cut:])
                for bad in ("'", "(", ")", "]", "}", " ", "\u00e9", ",", "."):
                    texts.append("@" + valid[:cut] + bad + valid[cut:])
                    texts.append("x @{" + valid[:cut] + bad + valid[cut:] + "} y")
    for _ in range(120 * SCALE):
        text = "".join(RNG.choice(ATOMS) for _ in range(RNG.randint(1, 9)))
        texts.append(RNG.choice(["@", "@{", "x @{", ""]) + text + RNG.choice(["", "}", "} y"]))
    for _ in range(10 * SCALE):  # long ones, shown around their fault
        valid = ", ".join(RNG.choice(VALID) for _ in range(RNG.randint(2, 6)))
        cut = RNG.randint(0, len(valid))
        bad = RNG.choice(["'", ")", "]", "\u00e9", "(", ""])
        texts.append("@concat(" + valid[:cut] + bad + valid[cut:] + ")")
        texts.append("prefix \u00e9\u00e9 @{concat(" + valid[:cut] + bad + valid[cut:] + ")} suffix")
    texts += ["", "@", "@@", "@{", "@{}", "plain", "@ ", "@\t", "@'a'", "@1", "@null", "@x", "@{'a'}{", "@a()@{b()}"]
    for text in texts:
        out.add(read_case(text))


# Evaluation -------------------------------------------------------------------------------

POOL: list[Any] = [
    None, True, False, 0, 1, -1, 2, 3, 7, 100, 2**64, -(2**70), 0.0, 1.5, -0.5, 1e308, 1e-7, 2.0,
    "", "a", "abc", "ABC", " a b ", "a,b,c", ",", "b", "\u00e9", "\u0130stanbul \u03a3\u0391\u03a3 \u00df", "\U0001f600x",
    "2026-01-31T09:05:07Z", "2026-01-31", "o", "s", "yyyy-MM-dd", "Day", "months", "[1, 2]", '{"a": 1}', "7",
    "1.5", "nan", "%41%zz%C3%A9", "status", "outputs", "body", "Read", "Each", "N",
    [], [1, 2, 3], [3, 1, 2], ["b", "a"], [1, "a"], [[1], [2]], [None, True], [1.5, 1, True], ["a", "abc"],
    {}, {"a": 1}, {"a": 1, "b": [1]}, {"body": {"x": 1}}, [{"n": 2}, {"n": 1}], [{"n": "b"}, {"m": 1}],
]
STATE: dict[str, Any] = {
    "trigger": {"title": "Phish", "count": 2, "hosts": ["web01", "web02"], "owner": None, "ratio": 2.5},
    "parameters": {"prefix": "SIR", "limit": 2, "labels": ["a", "b"], "a": None},
    "results": {
        "Read": {"name": "Read", "status": "Succeeded", "outputs": {"statusCode": 200, "body": {"a": 1}}},
        "Compose": {"status": "Succeeded", "outputs": "text"},
        "Skipped": {"status": "Skipped"},
        "abc": {"outputs": [1, 2]},
        "a": {},
        "b": [1, "outputs"],
        "status": "outputs here",
        "N": 5,
    },
    "variables": {"rows": [1], "text": "a", "count": 3, "a": {"b": None}},
    "items": [["Each", "outer"], [None, {"n": 1}]],
    "iterations": {"Poll": 2, "a": 0},
    "scopes": {"Try": ["Read", "Never", "Skipped"], "a": []},
    "now": "2026-01-31T09:05:07.123456Z",
    "workflow_name": "router",
}
EMPTY_STATE: dict[str, Any] = {}

PURE = [
    "concat", "coalesce", "string", "if", "and", "or", "not", "equals", "greater", "greaterOrEquals", "less",
    "lessOrEquals", "length", "empty", "join", "take", "skip", "first", "last", "split", "toLower", "toUpper",
    "trim", "startsWith", "endsWith", "indexOf", "substring", "replace", "contains", "union", "createArray",
    "int", "float", "add", "sub", "mul", "json", "decodeUriComponent", "encodeUriComponent", "lastIndexOf",
    "min", "max", "sort", "reverse", "intersection", "range", "addProperty", "setProperty", "removeProperty",
    "formatDateTime", "addToTime", "subtractFromTime", "addSeconds", "addMinutes", "addHours", "addDays",
    "startOfHour", "startOfDay", "startOfMonth", "dayOfMonth", "dayOfWeek", "dayOfYear",
]
STATEFUL = [
    "triggerBody", "triggerOutputs", "parameters", "variables", "item", "items", "iterationIndexes", "actions",
    "outputs", "body", "result", "utcNow", "guid", "workflow",
]
OTHER = ["div", "mod", "ticks", "base64", "concatt", "lenght", "TFTPL_TOKEN", "decodeBase64", "parse", "actionBody", "x"]


def evaluator_for(state: dict[str, Any]) -> Evaluator:
    state = copy(state)
    now = state.get("now")
    return Evaluator(
        trigger=state.get("trigger"),
        parameters=state.get("parameters") or {},
        results=state.get("results") or {},
        variables=state.get("variables") or {},
        items=[(loop, item) for loop, item in state.get("items") or []],
        iterations=state.get("iterations") or {},
        scopes=state.get("scopes") or {},
        now=timestamps.parse_timestamp(now) if now else None,
        workflow_name=state.get("workflow_name"),
    )


def too_big(name: str, args: list[Any]) -> bool:
    """A call whose result would fill the memory, which no run could finish."""
    whole = [a for a in args if isinstance(a, int) and not isinstance(a, bool) and abs(a) > 10**6]
    if not whole:
        return False
    lowered = name.lower()
    if lowered == "range":
        return len(args) == 2 and isinstance(args[0], int) and isinstance(args[1], int) and args[1] > 10**6
    if lowered == "mul" and len(args) == 2:
        return any(isinstance(a, str | list) and len(a) > 0 for a in args) and all(w > 0 for w in whole)
    return False


def call_case(name: str, args: list[Any], state: dict[str, Any]) -> dict[str, Any] | None:
    if too_big(name, args):
        return None
    case: dict[str, Any] = {"kind": "call", "name": name, "args": args}
    if state:
        case["state"] = "full"
    evaluator = evaluator_for(state)
    arguments = copy(args)
    case["want"] = attempt(lambda: shown(evaluator.call(name, arguments)))
    return case


TYPED: dict[str, list[Any]] = {
    "text": [v for v in POOL if isinstance(v, str)],
    "whole": [v for v in POOL if isinstance(v, int)] + [4, 5, 6, -2, -3, 10],
    "number": [v for v in POOL if isinstance(v, int | float)],
    "array": [v for v in POOL if isinstance(v, list)],
    "object": [v for v in POOL if isinstance(v, dict)],
    "any": POOL,
    "stamp": ["2026-01-31T09:05:07Z", "2026-01-31", "2024-02-29T23:59:59.999999+05:30", "0001-01-01", "9999-12-31T23:59:59Z", "x"],
    "layout": ["o", "s", "u", "r", "R", "D", "yyyy-MM-dd", "dddd, d MMMM yyyy h:mm tt", "HH:mm:ss.fffK", "", "'x' \\y \"z\" zzz"],
    "unit": ["Second", "minutes", "HOUR", "Day", "Weeks", "Month", "year", "Years", "ss", "s", "", "Fortnight"],
}
SHAPES: dict[str, list[str]] = {
    "substring": ["text", "whole", "whole"], "take": ["any", "whole"], "skip": ["any", "whole"],
    "split": ["text", "text"], "replace": ["text", "text", "text"], "indexOf": ["text", "text"],
    "lastIndexOf": ["text", "text"], "startsWith": ["text", "text"], "endsWith": ["text", "text"],
    "join": ["array", "text"], "contains": ["any", "any"], "union": ["array", "array"],
    "intersection": ["array", "array", "array"], "add": ["number", "number"], "sub": ["number", "number"],
    "mul": ["number", "number"], "equals": ["any", "any"], "greater": ["number", "number"],
    "less": ["text", "text"], "greaterOrEquals": ["array", "array"], "lessOrEquals": ["any", "any"],
    "range": ["whole", "whole"], "min": ["number", "number", "number"], "max": ["array"], "sort": ["array", "text"],
    "addProperty": ["object", "any", "any"], "setProperty": ["object", "any", "any"],
    "removeProperty": ["object", "any"], "formatDateTime": ["stamp", "layout"],
    "addToTime": ["stamp", "whole", "unit", "layout"], "subtractFromTime": ["stamp", "whole", "unit", "layout"],
    "addDays": ["stamp", "whole", "layout"], "addHours": ["stamp", "whole"], "addMinutes": ["stamp", "whole"],
    "addSeconds": ["stamp", "whole", "layout"], "startOfDay": ["stamp", "layout"], "startOfHour": ["stamp"],
    "startOfMonth": ["stamp", "layout"], "dayOfWeek": ["stamp"], "dayOfMonth": ["stamp"], "dayOfYear": ["stamp"],
    "if": ["any", "any", "any"], "concat": ["text", "text", "any"], "coalesce": ["any", "any"],
    "utcNow": ["layout"], "guid": ["text"], "parameters": ["text"], "actions": ["text"], "outputs": ["text"],
    "body": ["text"], "result": ["text"], "variables": ["text"], "items": ["any"], "iterationIndexes": ["text"],
}


def call_cases(out: Writer) -> None:
    def add(name: str, args: list[Any], state: dict[str, Any]) -> None:
        case = call_case(name, args, state)
        if case is not None:
            out.add(case)

    for name in PURE + STATEFUL + OTHER:
        state = STATE if name in STATEFUL else EMPTY_STATE
        add(name, [], state)
        spelled = RNG.choice([name, name.upper(), name.lower()])
        for value in some(POOL, 5):
            add(spelled, [value], state)
        for count, many in ((2, 3), (3, 2), (4, 1), (5, 1)):
            for _ in range(many * SCALE * (4 if MORE else 1)):
                add(name, [RNG.choice(POOL) for _ in range(count)], state)
        if name in STATEFUL:
            add(name, [], EMPTY_STATE)
            add(name, ["Read"], EMPTY_STATE)
    for name, shape in SHAPES.items():
        state = STATE if name in STATEFUL else EMPTY_STATE
        for _ in range(3 * SCALE * (4 if MORE else 1)):
            add(name, [RNG.choice(TYPED[kind]) for kind in shape], state)


INT_TEXTS = [
    "7", " 12 ", "+5", "-0", "0x10", "1_000", "\uff11\uff12", "\u0663", "12abc", "", " ", "1.0", "1e3", "0b1", "-",
    "+", "--1", "1__0", "_1", "1_", "\t-42\n", "0", "00", "007", "9" * 4300, "9" * 4301, "-" + "9" * 4301, "1 2",
    "\u00a012\u2003", "12\x00", "\x1f12\x1e", "\u00b2", "\u0661\u0662\u0663", "1\u00e9", "\u0663.\u0665", "0o17", "1,000",
    "a" * 300, "\u00e9" * 250, "'", '"', "\\", "1\n2", "\u2460", "1" + "0" * 30,
]
FLOAT_TEXTS = [
    "1.5", "1e400", "-1e400", "-inf", "Infinity", "+INFINITY", "nan", "-NaN", "1_0.5", "1_.5", ".5", "5.", "1e", "1e+",
    "0x1p3", " 1 ", "\uff11.\uff15", "1__0", "_1", "infinit", "in", "", " ", ".", "1.2.3", "1e5", "1E-5", "-.5e-3",
    "1e-400", "4.9e-324", "2.5e-324", "1.7976931348623157e308", "1.7976931348623159e308", "+.0", "-0.0", "0.1",
    "1_000.000_1e1_0", "1e1_", "\u00a01.5\u2003", "1.5\x00", "\u0661\u0662.\u0665", "1,5", "nanx", "i", "+", "-", "1f", "1d", "0b1",
    "1." + "0" * 400 + "1", "9" * 400, "0." + "0" * 330 + "1", "123456789012345678", "0.30000000000000004",
]
JSON_VALID = '{"a": [1, 2.5, -3e2, true, false, null, "x\\n\\u00e9\\ud83d\\ude00"], "b": {"c": {}}, "": []}'
JSON_TEXTS = [
    "", " ", "null", " true ", "nul", "[1,]", "[1 2]", '{"a" 1}', '{"a": 1,}', "{a: 1}", '{"a": 1, "a": 2, "b": 3, "a": 4}',
    "NaN", "-Infinity", "Infinity", "[NaN, Infinity]", "-", "-x", "01", "1.", "1.e3", "1e", "1e+", "1E5", "-0", "-0.0",
    "1e400", "9" * 30, "9" * 4301, "[" + "9" * 4301 + "]", '"\\x"', '"\\u12"', '"\\u12g4"', '"\\ud83d"', '"\\ud83d\\u0041"',
    '"\\ude00\\ud83d"', '"tab\there"', '"line\nbreak"', '"\x7f"', "\ufeff1", "1 2", "[1]\n\n x", "[\n1,\n2\n,\n]", '"abc',
    '"abc\\', "{", "[", '{"a"', '{"a":', '{"a": 1', "[1", "[1,", '{"a": {"b": [1, {"c": "d"}]}}', "'a'", "tru", "True",
    '{"a": 1} ', "\t[\r\n]\t", "[[[[[[[[1]]]]]]]]", "\u00a0 1", "1\u00a0", '"\u00e9\U0001f600"', '{"\\u0061": 1, "a": 2}',
    "1.0", "1.50", "1e2", "0.1e-2", "-1E+2", "123456789012345678901234567890", "1.7976931348623159e308", "[1.0, 1, true]",
    '{"x": [1, 2', '{"x": }', "[,1]", "[1,,2]", '{,"a": 1}', '{"a": 1 "b": 2}', '{"a": 1, 2}', '"\\ud83d\\ude00"', "nulll",
]
STAMPS = [
    "2026-01-31T09:05:07Z", "2026-01-31T09:05:07.1234567Z", "2026-01-31T10:05:07+01:00", "2026-01-31 09:05:07",
    "20260131T090507", "20260131", "2026-W05-6", "2026W05", "2026W056T12", "2026-01-31T09", "2026-01-31T0905",
    "2026-01-31T09:05:07,5", "2026-01-31T09:05:07.123456789-05:30:15.5", "2024-02-29", "2023-02-29",
    "0001-01-01T00:00:00+00:01", "9999-12-31T23:59:59-00:01", "2026-01-31T24:00:00", "2026-01-31T23:60:00",
    "2026-01-31T09:05:07+24:00", "2026-01-31T09:05:07-23:59:59.999999", "  2026-01-31  ", "2026-01-31T",
    "2026-01-31Z", "2026-1-31", "2026-01-31t09:05", "2026-01-31\u00e909:05", "2026-01-31\U0001f60009:05",
    "2026-W53-1", "2020-W53-7", "2026-W00-1", "2026-W05-8", "2026-W05-0", "0000-01-01", "2026-13-01", "2026-00-10",
    "2026-01-00", "2026-01-32", "2026-04-31", "2026-01-31T09:05:07+00:00:00.5", "2026-01-31T12:30:Z",
    "2026-01-31T12:30:45:5", "2026-01-31T123045123", "2026-01-31T09:05:07z", "2026-01-31T09:05:07 Z", "2026-W05-",
    "2026-W1", "2026-W05-6T10:00+02", "2026W0561200", "2026-01-31T09.5", "2026-01-31T09:05.5", "\u0662\u0660\u0662\u0666-01-31",
    "2026-01-31T09:05:07+0100", "2026-01-31T09:05:07+01", "2026-01-31T09:05:07+1", "2026-01-31T09:05:07+01:0",
    "2026-01-31T09:05:07.+01:00", "2026-01-31T09:05:07.1+", "2026-01-31T09:05:07-", "2026-01-31T-09:05", "20260131T",
    "2026-01-31T09:05:07.1234567890123Z", "2026-01-31T09:05:07.12345x", "1999-12-31T23:59:59.999999", "yesterday", "",
    "2026-01-31\u20ac09:05", "2026-01-31\u200309:05:07Z", "2026-01-31\u00a009", "2026-W05x6", "2026-W056", "2026W05-6", "2026-W05-6-", "2026-W5-6",
    "2026-Wxx-1", "2026-W05-x", "2020-W53-1", "2021-W53-1", "2015-W53-7", "2026-W52-7", "2026-W01-1", "2027-W01-1", "0001-W01-1", "9999-W52-7",
    "9999-W52-5", "9999-W52-6", "0001-W01-7", "2024-W01-1T00", "2026-W05-6T09:05:07+01:00", "2026W056T090507Z",
]
LAYOUTS = [
    "o", "O", "s", "S", "u", "U", "r", "R", "D", "d", "y", "K", "z", "'", "\\", "x", "yyyy-MM-dd", "dd/MM/yy HH:mm",
    "d MMMM yyyy, dddd", "h:mm tt", "H:m:s.fff", "ss.FFFFFFF", "'at' HH\\h zzz K", '"day" d', "yyyyy y yy yyy", "M MM MMM MMMM MMMMM",
    "d dd ddd dddd ddddd", "H HH HHH h hh hhh m mm mmm s ss sss", "f ff fff ffff fffff ffffff fffffff ffffffff", "F FF FFFFFF FFFFFFFF",
    "t tt ttt", "z zz zzz zzzz K KK", "'unclosed", '"unclosed', "trailing\\", "\\'x\\'", "''", '""', "'a''b'", "%d", "g", "yyyy'T'",
    "\u00e9 yyyy \U0001f600", "yyyy\nMM", "", "  ", "yyyyMMddHHmmssfffffff", "dddd d'th' MMMM", "hh:mm:ss t",
]
TEXTS = [
    "@triggerBody()?['count']", "@{triggerBody()?['count']}", "Hosts: @{join(triggerBody()?['hosts'], ', ')}!",
    "@@{not an expression}", "@triggerBody()['hosts'][0]", "@triggerBody()['hosts'][true]", "@triggerBody()['hosts'][1.0]",
    "@triggerBody()['hosts'][-1]", "@triggerBody()['hosts']?[-1]", "@triggerBody()['hosts']['x']", "@triggerBody()?['hosts']?['x']",
    "@triggerBody()[createArray()]", "@triggerBody()['hosts'][createArray()]", "@triggerBody()?[null]", "@triggerBody()[null]",
    "@triggerBody()['title'][0]", "@triggerBody()['title']?[0]", "@triggerBody()['count']['x']", "@triggerBody()['count']?['x']",
    "@triggerBody()['ratio'][0]", "@true['x']", "@null?['x']['y']", "@null['x']", "@null[1]", "@null?[1]", "@'a'['b']",
    "@1[2]", "@1.5?[2]", "@json('{\"1\": 2}')[1]", "@json('{\"1\": 2}')['1']", "@setProperty(json('{}'), 1, 'x')[1]",
    "@setProperty(json('{}'), 1, 'x')[true]", "@setProperty(json('{}'), 1, 'x')[1.0]", "@setProperty(json('{}'), true, 'x')",
    "@setProperty(setProperty(json('{}'), 1, 'a'), true, 'b')", "@setProperty(setProperty(json('{\"1\": 0}'), 1, 'a'), 1.0, 'b')",
    "@{setProperty(setProperty(json('{\"1\": 0}'), 1, 'a'), null, 'b')}", "@string(setProperty(json('{}'), 1.5, float('nan')))",
    "@addProperty(setProperty(json('{}'), 1, 'a'), true, 'b')", "@removeProperty(setProperty(json('{}'), 1, 'a'), true)",
    "@contains(setProperty(json('{}'), 1, 'a'), 1.0)", "@union(setProperty(json('{}'), 1, 'a'), createArray(true, 1, 1.0, 'a'))",
    "@string(float('nan'))", "@string(float('-inf'))", "@{float('inf')}", "@{createArray(float('nan'), float('inf'))}",
    "@equals(float('nan'), float('nan'))", "@greater(float('nan'), 1)", "@less(1, float('nan'))", "@max(float('nan'), 1, 2)",
    "@max(1, float('nan'), 2)", "@min(2, float('nan'), 1)", "@sort(createArray(3, float('nan'), 1, 2, float('nan'), 0))",
    "@contains(createArray(float('nan')), float('nan'))", "@union(createArray(float('nan')), createArray(float('nan')))",
    # Python finds a NaN in a list or a dict by which object it is, and its json reads every NaN as one object.
    "@union(json('[NaN]'), json('[NaN]'))", "@contains(json('[NaN, 1]'), json('NaN'))", "@equals(json('[NaN]'), json('[NaN]'))",
    "@equals(json('NaN'), json('NaN'))", "@lessOrEquals(json('[NaN]'), json('[NaN]'))", "@less(json('[NaN]'), json('[NaN, 1]'))",
    "@greater(json('[NaN, 2]'), json('[NaN, 1]'))", "@intersection(json('[NaN, 1]'), json('[NaN]'))", "@union(createArray(float('nan')), json('[NaN]'))",
    "@setProperty(setProperty(json('{}'), json('NaN'), 1), json('NaN'), 2)", "@setProperty(setProperty(json('{}'), float('nan'), 1), float('nan'), 2)",
    "@contains(setProperty(json('{}'), json('NaN'), 1), json('NaN'))", "@contains(setProperty(json('{}'), float('nan'), 1), float('nan'))",
    "@removeProperty(setProperty(json('{}'), json('NaN'), 1), json('NaN'))", "@addProperty(setProperty(json('{}'), json('NaN'), 1), json('NaN'), 2)",
    "@setProperty(json('{}'), json('NaN'), 1)[json('NaN')]", "@setProperty(json('{}'), json('NaN'), 1)?[float('nan')]",
    "@equals(setProperty(json('{}'), 'a', json('NaN')), setProperty(json('{}'), 'a', json('NaN')))",
    "@equals(setProperty(json('{}'), 'a', float('nan')), setProperty(json('{}'), 'a', float('nan')))",
    "@sort(json('[NaN, 1, NaN, 0]'))", "@max(json('[NaN, 1]'))", "@min(json('[1, NaN]'))", "@string(json('[NaN]'))", "@{json('NaN')}",
    "@equals(first(json('[NaN]')), first(json('[NaN]')))", "@contains(createArray(first(json('[NaN]'))), last(json('[NaN]')))",
    "@contains(json('[NaN]'), add(json('NaN'), 0))", "@contains(json('[NaN]'), float(json('NaN')))", "@contains(json('[NaN]'), mul(json('NaN'), 1))",
    "@contains(json('[NaN]'), min(json('NaN'), 1))", "@contains(json('[NaN]'), max(1, json('NaN')))", "@contains(json('[NaN]'), coalesce(null, json('NaN')))",
    "@contains(json('[NaN]'), if(true, json('NaN'), 0))", "@contains(json('[NaN]'), sub(json('NaN'), json('NaN')))",
    "@contains(createArray(float('nan')), float('nan'))", "@contains(union(json('[NaN]'), json('[1]')), json('NaN'))",
    "@contains(take(json('[NaN, 1]'), 1), json('NaN'))", "@contains(reverse(json('[1, NaN]')), json('NaN'))", "@contains(sort(json('[NaN]')), json('NaN'))",
    "@equals(createArray(json('[NaN]')), createArray(json('[NaN]')))", "@contains(createArray(json('[NaN]')), json('[NaN]'))",
    "@union(createArray(json('[NaN]')), createArray(json('[NaN]')))", "@int(json('NaN'))", "@float(json('NaN'))", "@not(json('NaN'))",
    "@and(json('NaN'), true)", "@if(json('NaN'), 1, 2)", "@empty(json('NaN'))", "@length(json('NaN'))", "@string(sub(float('inf'), float('inf')))",
    "@contains(createArray(sub(float('inf'), float('inf'))), sub(float('inf'), float('inf')))", "@mul(float('inf'), 0)", "@add(float('inf'), float('-inf'))",
    "@int(float('nan'))", "@int(float('inf'))", "@int(1e308)", "@int(-1.9)", "@int(true)", "@int(null)", "@float(true)",
    "@float(null)", "@float(createArray())", "@int(createArray())", "@int('5', 'x')", "@float(1, 2)", "@int()", "@float()",
    "@add(1, true)", "@add(true, true)", "@add(1.5, true)", "@sub(true, false)", "@mul(true, 'ab')", "@mul('ab', 3)",
    "@mul(createArray(1), 2)", "@mul(2, createArray(1, 'a'))", "@mul('ab', -1)", "@mul('ab', 1.5)", "@mul('ab', 'cd')",
    "@add('a', 'b')", "@add('a', 1)", "@add(1, 'a')", "@add(createArray(1), createArray(2))", "@add(createArray(1), 'a')",
    "@add(null, 1)", "@sub('a', 'b')", "@sub(createArray(), createArray())", "@add(json('{}'), json('{}'))",
    "@add(9007199254740993, 0.0)", "@add(18446744073709551616, 1)", "@mul(18446744073709551616, 18446744073709551616)",
    "@mul(1e308, 10)", "@sub(1e308, -1e308)", "@add(123456789012345678901234567890, 0.5)", "@mul(1e200, 1e200)",
    "@equals(1, 1.0)", "@equals(1, true)", "@equals('1', 1)", "@equals(null, null)", "@equals(createArray(1, 2.0), createArray(1.0, 2))",
    "@equals(json('{\"a\": 1, \"b\": 2}'), json('{\"b\": 2.0, \"a\": true}'))", "@equals(9007199254740993, 9007199254740992.0)",
    "@greater(9007199254740993, 9007199254740992.0)", "@less(createArray(1, 2), createArray(1, 3))", "@less(createArray(1, 'a'), createArray(1, 2))",
    "@less(createArray(1), createArray(1, 2))", "@greaterOrEquals('b', 'a')", "@less('a', 1)", "@greater(null, null)", "@lessOrEquals(true, 1)",
    "@less(json('{}'), json('{}'))", "@greater('\u00e9', 'z')", "@less('\U0001f600', '\uffff')", "@less(createArray(json('{}')), createArray(json('{}')))",
    "@length('\U0001f600\u00e9')", "@length(json('{\"a\": 1}'))", "@length(5)", "@length(true)", "@empty(5)", "@empty(json('{}'))",
    "@first('\U0001f600x')", "@last('x\U0001f600')", "@first('')", "@last('')", "@first(json('{}'))", "@last(5)",
    "@take('h\u00e9llo', 2)", "@take('hello', -1)", "@skip('hello', -2)", "@take(createArray(1, 2, 3), true)", "@skip(createArray(1, 2, 3), null)",
    "@take('abc', '1')", "@take(json('{}'), 1)", "@take(json('{}'), createArray())", "@take(null, 1)", "@take(5, 1)", "@skip('abc', 1.0)",
    "@take('abc', 18446744073709551616)", "@skip('abc', -18446744073709551616)", "@reverse('h\u00e9llo')", "@reverse(json('{}'))", "@reverse(5)",
    "@substring('h\u00e9llo', 1, 2)", "@substring('hello', 5)", "@substring('hello', 6)", "@substring('hello', -1)", "@substring('hello', 0, 0)",
    "@substring('hello', 2, -1)", "@substring('hello', 4, -5)", "@substring('hello', true)", "@substring('hello', 1.0)", "@substring('hello', '1')",
    "@substring('hello', 1, '1')", "@substring('hello', null)", "@substring('hello', 1, null)", "@substring('hello', 0, 1.5)", "@substring(5, 1)",
    "@split('a b\tc\u00a0d\u2003e\x1ff', null)", "@split(' a  b ', ' ')", "@split('abc', '')", "@split('abc', 1)", "@split('a\u00e9b\u00e9', '\u00e9')",
    "@split('', ',')", "@split('', null)", "@replace('aaa', '', '-')", "@replace('h\u00e9', '', '.')", "@replace('abc', 'b', 1)", "@replace('abc', 1, 'b')",
    "@indexOf('h\u00e9llo\U0001f600x', 'x')", "@indexOf('hello', '')", "@lastIndexOf('h\u00e9llo', '')", "@indexOf('hello', 'z')", "@indexOf('hello', 1)",
    "@lastIndexOf('\U0001f600a\U0001f600a', 'a')", "@startsWith('abc', '')", "@endsWith('abc', 1)", "@startsWith('abc', createArray('a'))",
    "@toLower('\u0130STANBUL \u03a3\u0391\u03a3 \u03a3 A\u03a3. \u00df\u1e9e \ufb01')", "@toUpper('\u00df \ufb01 \u0149 \u01f0 \u0390 \u1f80 \u1e9e i\u0307 \u03c2')",
    "@toLower('\u1e9e\u212a\u2126\u01c5 \u03a3')", "@toUpper('\u01c6\u01c5\u00b5\u017f\u1fb3')", "@trim('\u00a0\u2003 a \x1f\u3000\u0085')", "@trim('\u200b a \ufeff')",
    "@toLower('A\u03a3\u0301')", "@toLower('\u03a3')", "@toLower('A.\u03a3')", "@toLower('A\u03a3B')", "@toLower('1\u03a3')", "@toLower('\u02b0\u03a3')",
    "@decodeUriComponent('%E2%82%AC %e2%82 %E2 %C3%28 %F0%9F%98%80 %ED%A0%80 %C0%AF %FF %')", "@decodeUriComponent('\u00e9%C3%A9%\u00e9%4')",
    "@decodeUriComponent('%F0%9F%98 x %F0%9F x %F0 x %F4%90%80%80 %E0%80%80 %80%BF')", "@decodeUriComponent('100%')", "@decodeUriComponent('%2')",
    "@decodeUriComponent('%zz%1G%g1%41%')", "@decodeUriComponent('a+b%2Bc')", "@encodeUriComponent('a b&c/d \u00e9~_.-!*()\U0001f600')",
    "@encodeUriComponent('')", "@decodeUriComponent('')", "@decodeUriComponent('%C3')", "@decodeUriComponent('%C3%')", "@decodeUriComponent('%E2%82x')",
    "@json('[1, 1.0, 1e2, -0, 0.1]')", "@string(json('{\"a\": [1.0, 1e2, 1E-7, 123456789012345678901234567890, \"\u00e9\"]}'))",
    "@{json('[1e16, 1e15, 0.0001, 0.00001, 1.5e300, -0.0]')}", "@{createArray(1, 'a', null, true, createArray(), json('{}'))}",
    "@string(null)", "@string('')", "@string(1.0)", "@string(100)", "@{null}", "@{true}@{false}@{1.5}@{'x'}", "@string(string(1.0))",
    "@concat()", "@concat(null)", "@concat('a', createArray())", "@concat('a', true)", "@coalesce()", "@coalesce(null, false, 1)",
    "@and()", "@or()", "@and(true, null)", "@or(false, 0)", "@not(null)", "@if(null, 1, 2)", "@if(1, 1, 2)",
    "@min('b', 'a')", "@max(createArray('a', 1))", "@min(createArray(1, 'a'))", "@max(1, 'a')", "@min(createArray(), 1)", "@min(createArray(createArray()))",
    "@max(true, 1)", "@max(1, true)", "@min(1.0, 1)", "@min(1, 1.0)", "@max('abc')", "@min(null)", "@min()", "@max(createArray(2), createArray(1, 5))",
    "@sort(createArray('b', 'a', 'C'))", "@sort(createArray(1, 'a'))", "@sort(createArray('a', 1))", "@sort(createArray(2, 1, 'a'))", "@sort(createArray(true, 0, 1.0, 1))",
    "@sort(createArray(createArray(2), createArray(1, 5), createArray()))", "@sort(json('[{\"n\": 2}, {\"n\": 1}]'))", "@sort(json('[{\"n\": 2}, {\"m\": 1}]'), 'n')",
    "@sort(json('[{\"n\": 2}, {\"n\": \"a\"}]'), 'n')", "@sort(createArray(1, 2), 'n')", "@sort(createArray('ab', 'ba'), 1)", "@sort(createArray('ab', 'b'), 1)",
    "@sort(createArray(createArray(1, 2), createArray(0, 1)), 1)", "@sort(createArray(createArray(1, 2)), 'x')", "@sort(json('[{\"n\": 1}]'), createArray())",
    "@sort(createArray('ab', 'ba'), 'x')", "@sort(createArray(), null)", "@sort(createArray(3, 1, 2), null)", "@sort(null)", "@sort(json('{}'))",
    "@range(0, 0)", "@range(5, -1)", "@range(-2, 4)", "@range(true, 2)", "@range(1, true)", "@range(1.0, 2)", "@range('a', 'b')", "@range(1, 'a')",
    "@range(createArray(), createArray())", "@range(18446744073709551616, 2)", "@range(null, 1)",
    "@union()", "@union('abc', 'bcd')", "@union(json('{\"a\": 1}'), createArray('a', 'b'))", "@union(1, 2)", "@union(createArray(1, 1.0, true, '1'))",
    "@union(createArray(createArray(1)), createArray(createArray(1.0)))", "@intersection('abc', 'bcd')", "@intersection(createArray(1, 2), 'ab')",
    "@intersection(createArray('a'), 'ab', json('{\"a\": 1}'))", "@intersection(createArray(1), 5)", "@intersection(createArray(createArray()), json('{}'))",
    "@intersection()", "@intersection(5)", "@intersection(createArray(1, 2, 2, 1))", "@contains('abc', 1)", "@contains(createArray(1), createArray())",
    "@contains(json('{\"a\": 1}'), createArray())", "@contains(json('{\"a\": 1}'), 1)", "@contains(createArray(1, 'a', null), null)", "@contains('abc', '')",
    "@contains(null, 'a')", "@contains(createArray(createArray(1)), createArray(1.0))", "@join(createArray(1, 'a', null, true, 1.5, createArray(1), json('{\"a\": 1}')), '-')",
    "@join(createArray(), 1)", "@join(createArray('a'), 1)", "@join(createArray('a'), null)", "@join(createArray('a', 'b'), createArray())", "@join('abc', ',')",
    "@join(createArray(float('nan')), ',')", "@addProperty(json('{\"a\": 1}'), createArray(), 1)", "@setProperty(json('{\"a\": 1}'), createArray(), 1)",
    "@setProperty(json('{\"a\": 1}'), json('{}'), 1)", "@removeProperty(json('{\"a\": 1}'), createArray())", "@addProperty(createArray(), 'a', 1)",
    "@setProperty(json('{\"a\": 1, \"b\": 2}'), 'a', 3)", "@setProperty(json('{\"a\": 1, \"b\": 2}'), 'c', 3)", "@addProperty(json('{\"b\": 1}'), 'a', json('{\"b\": 1}'))",
    "@parameters('prefix')", "@parameters('a')", "@parameters('nope')", "@parameters(1)", "@parameters(null)", "@parameters(createArray())", "@parameters()",
    "@parameters('a', 'b')", "@variables('rows')", "@variables(true)", "@variables(json('{}'))", "@item()", "@item(1)", "@items('Each')", "@items(null)",
    "@items('Nope')", "@items(createArray())", "@iterationIndexes('Poll')", "@iterationIndexes(2)", "@iterationIndexes(createArray())",
    "@actions('Read')", "@actions('Read')?['outputs']?['body']", "@actions('Nope')", "@actions(1)", "@actions(createArray())", "@outputs('Read')",
    "@outputs('Compose')", "@outputs('Skipped')", "@outputs('abc')", "@outputs('a')", "@outputs('b')", "@outputs('status')", "@outputs('N')",
    "@body('Read')", "@body('Compose')", "@body('abc')", "@body('Skipped')", "@result('Try')", "@result('a')", "@result('Read')", "@result(createArray())",
    "@result()", "@utcNow()", "@utcNow('s')", "@utcNow('D')", "@utcNow(1)", "@utcNow('o', 's')", "@guid()", "@guid('N')", "@guid('x')", "@guid(1)",
    "@workflow()", "@workflow()['run']['name']", "@workflow(1)", "@triggerBody(1)", "@triggerOutputs()", "@triggerOutputs(1)", "@triggerOutputs()?['headers']",
    "@div(1, 2)", "@mod(5, 2)", "@concatt('a')", "@base64('a')", "@TFTPL_TOKEN()", "@x_TFTPL_TOKEN('a')", "@decodeBase64('a')", "@parse('1')",
    "@actionBody('Read')", "@concat('a', )", "x @{a(", "@{a()} @{b(}", "@", "@{}", "@ ", "@{ }", "@{'a'} @{", "@concat(TFTPL_TOKEN, 'x')",
    "@{TFTPL_TOKEN}", "@TFTPL_TOKEN", "text only", "", "@'literal'", "@12", "@-1.5", "@null", "@true", "@{'it''s'} @@{ @{1}",
]
CONDITIONS: list[Any] = [
    "@equals(triggerBody()?['count'], 2)", "@triggerBody()?['title']", True, False, None, 1, "true", "@true", "@{true}", "@null", [], [True],
    {"and": [{"equals": ["@triggerBody()?['title']", "Phish"]}, {"not": {"contains": ["@triggerBody()?['hosts']", "web03"]}},
             {"or": [{"greater": ["@triggerBody()?['count']", 5]}, {"startsWith": ["ab", "a"]}]}]},
    {"equals": [1, 1], "less": [1, 2]}, {}, {"and": []}, {"or": []}, {"and": [True, False]}, {"or": [False, "@true"]}, {"and": [True, 1]},
    {"not": True}, {"not": "@false"}, {"not": 1}, {"not": {"equals": [1, 2]}}, {"equals": [1]}, {"equals": [1, 2, 3]}, {"equals": 5},
    {"equals": "ab"}, {"equals": {"a": 1, "b": 2}}, {"and": 5}, {"and": "ab"}, {"or": {"a": 1}}, {"and": None}, {"length": ["abc"]},
    {"length": [""]}, {"concat": ["", ""]}, {"concat": ["a"]}, {"nope": [1]}, {"ticks": [1]}, {"EQUALS": ["a", "a"]}, {"contains": ["@triggerBody()", "title"]},
    {"greater": ["a", 1]}, {"not": {"and": [{"or": [False, {"equals": [None, None]}]}]}}, {"and": [{"equals": ["@item()", 1]}]},
    {"coalesce": [None, 0]}, {"createArray": []}, {"createArray": [1]}, {"json": ["{}"]}, {"json": ['{"a": 1}']}, {"triggerBody": []},
]


def value_case(raws: list[Any], state: dict[str, Any], kind: str = "value") -> dict[str, Any]:
    case: dict[str, Any] = {"kind": kind, "raws": raws}
    if state:
        case["state"] = "full"
    evaluator = evaluator_for(state)
    run = evaluator.condition if kind == "condition" else evaluator.value
    case["want"] = [attempt(lambda raw=raw: shown(run(copy(raw)))) for raw in raws]
    return case


def quoted(text: str) -> str:
    return "'" + text.replace("'", "''") + "'"


def banded(runs: int, bands: int, each: int) -> list[int]:
    """Runs to merge that take long turns from each side, which is what sets Python's sort
    galloping: each run holds its own bands of values, and now and then one from anywhere."""
    values: list[int] = []
    for run in range(runs):
        chosen: list[int] = []
        for band in range(bands):
            low = (band * runs + run) * 100
            for _ in range(each + RNG.randint(0, each)):
                chosen.append(low + RNG.randint(0, 99) if RNG.random() < 0.95 else RNG.randint(0, bands * runs * 100))
        chosen.sort(reverse=RNG.random() < 0.25)
        values.extend(chosen)
    return values


def banded_cases(out: Writer) -> None:
    """Sorts that gallop, of numbers and of rows by a key that many share (which shows
    whether equal rows keep their order)."""
    shapes = [(2, 4, 12), (2, 3, 40), (3, 5, 10), (5, 4, 9), (8, 3, 8), (2, 2, 70)]
    if MORE:
        shapes += [(RNG.randint(2, 12), RNG.randint(1, 8), RNG.randint(7, 60)) for _ in range(6 * SCALE)]
    for position, (runs, bands, each) in enumerate(shapes):
        values = banded(runs, bands, each)
        out.add(call_case("sort", [values], EMPTY_STATE))
        if MORE or position in (1, 4):
            rows = [{"n": value // 250, "i": index} for index, value in enumerate(values)]
            out.add(call_case("sort", [rows, "n"], EMPTY_STATE))
            out.add(call_case("sort", [[[value // 250, index % 7] for index, value in enumerate(values)]], EMPTY_STATE))


def sort_cases(out: Writer) -> None:
    """Long lists, which take every part of Python's sort: runs, galloping, merges."""
    sizes = [2, 3, 5, 9, 31, 32, 33, 63, 64, 65, 100, 129, 200, 257, 500, 1000] if MORE else [5, 33, 65, 130]
    for size in sizes:
        for flavour in range(8) if MORE else (0, 2, 4, 6):
            values: list[str] = []
            for position in range(size):
                pick = RNG.random()
                if flavour == 0:
                    values.append(str(RNG.randint(0, size)))
                elif flavour == 1:
                    values.append(str(position // 7 * 7 + RNG.randint(0, 3)))  # runs
                elif flavour == 2:
                    values.append("float('nan')" if pick < 0.08 else str(RNG.randint(0, 50)))
                elif flavour == 3:
                    values.append(f"createArray({RNG.randint(0, 3)}, '{position}')")
                elif flavour == 4:
                    values.append("'x'" if position == RNG.randint(0, size) or pick < 0.01 else str(RNG.randint(0, size)))
                elif flavour == 5:
                    values.append(str(size - position if pick < 0.9 else RNG.randint(0, size)))  # falling
                elif flavour == 6:
                    values.append(f"createArray({RNG.choice(['1', '1.0', 'true'])}, {position})" if pick < 0.5 else f"createArray(0, {position})")
                else:
                    values.append(f"float('{RNG.choice(['nan', '1', '2', 'inf', '-inf', '0.5'])}')")
            listed = ", ".join(values)
            out.add(value_case([f"@sort(createArray({listed}))", f"@{{max(createArray({listed}))}}", f"@{{min(createArray({listed}))}}"], EMPTY_STATE))
    for size in (40, 70, 150) if MORE else (40, 70):
        rows = [{"n": RNG.choice([RNG.randint(0, 9), float(RNG.randint(0, 9)), True]), "i": position} for position in range(size)]
        out.add(call_case("sort", [rows, "n"], EMPTY_STATE))
        rows[size // 2] = {"n": "x", "i": -1}
        out.add(call_case("sort", [rows, "n"], EMPTY_STATE))
        rows[size // 3] = {"i": -2}
        out.add(call_case("sort", [rows, "n"], EMPTY_STATE))


LEAVES = [
    "null", "true", "false", "0", "1", "2", "3", "-1", "12", "1.5", "-0.5", "2.0", "18446744073709551616", "''", "'a'", "'abc'", "'a,b'",
    "' B '", "'\u00e9'", "'2026-01-31T09:05:07Z'", "'yyyy-MM-dd'", "'Day'", "'n'", "'title'", "'[1, 2.0]'", "'{\"a\": 1}'", "'7'", "'1.5'", "'%41'",
    "triggerBody()", "triggerBody()?['hosts']", "triggerBody()?['count']", "triggerBody()?['ratio']", "triggerBody()['title']",
    "variables('rows')", "variables('text')", "variables('count')", "parameters('labels')", "parameters('limit')", "item()", "items('Each')",
    "body('Read')", "outputs('Compose')", "actions('Read')", "result('Try')", "utcNow()", "guid()", "workflow()", "iterationIndexes('Poll')",
    "createArray()", "json('{}')", "float('nan')", "float('inf')",
]
NESTABLE = [name for name in PURE if name not in ("range", "mul")]


def nested(depth: int) -> str:
    """An expression made at random: calls in calls, with an index now and then."""
    if depth == 0 or RNG.random() < 0.25:
        return RNG.choice(LEAVES)
    pick = RNG.random()
    if pick < 0.06:
        return f"range({RNG.choice(['0', '1', '-2', nested(0)])}, {RNG.choice(['0', '3', '5', nested(0)])})"
    if pick < 0.12:
        return f"mul({nested(depth - 1)}, {RNG.choice(['2', '3', '1.5', '-1', 'true', nested(0)])})"
    if pick < 0.2:
        key = RNG.choice(["0", "1", "-1", "'a'", "'n'", "'hosts'", "'body'", "'status'", "true", "1.0", "null", nested(0)])
        return f"{nested(depth - 1)}{RNG.choice(['?', ''])}[{key}]"
    name = RNG.choice(NESTABLE)
    shape = SHAPES.get(name)
    count = len(shape) if shape and RNG.random() < 0.8 else RNG.randint(0, 3)
    return f"{name}({', '.join(nested(depth - 1) for _ in range(count))})"


# What each function takes, by the kind of value each argument is, and what kind it gives:
# enough to write nested expressions that mostly evaluate, so that what one function gives
# is what the next is given.
TAKES: dict[str, list[str]] = {
    "concat": ["text", "text"], "string": ["any"], "toLower": ["text"], "toUpper": ["text"], "trim": ["text"],
    "substring": ["text", "small", "small"], "replace": ["text", "text", "text"], "join": ["array", "text"],
    "formatDateTime": ["stamp", "layout"], "addToTime": ["stamp", "small", "unit"], "subtractFromTime": ["stamp", "small", "unit", "layout"],
    "addSeconds": ["stamp", "small"], "addMinutes": ["stamp", "small"], "addHours": ["stamp", "small", "layout"], "addDays": ["stamp", "small"],
    "startOfHour": ["stamp"], "startOfDay": ["stamp", "layout"], "startOfMonth": ["stamp"], "encodeUriComponent": ["text"],
    "decodeUriComponent": ["text"], "length": ["any"], "indexOf": ["text", "text"], "lastIndexOf": ["text", "text"], "int": ["digits"],
    "dayOfMonth": ["stamp"], "dayOfWeek": ["stamp"], "dayOfYear": ["stamp"], "add": ["number", "number"], "sub": ["number", "number"],
    "mul": ["number", "small"], "min": ["number", "number"], "max": ["array"], "float": ["digits"], "and": ["bool", "bool"],
    "or": ["bool", "bool"], "not": ["bool"], "equals": ["any", "any"], "greater": ["number", "number"],
    "greaterOrEquals": ["number", "number"], "less": ["text", "text"], "lessOrEquals": ["number", "number"], "empty": ["any"],
    "startsWith": ["text", "text"], "endsWith": ["text", "text"], "contains": ["any", "any"], "createArray": ["any", "any"],
    "split": ["text", "text"], "union": ["array", "array"], "intersection": ["array", "array"], "take": ["array", "small"],
    "skip": ["array", "small"], "sort": ["array"], "reverse": ["array"], "range": ["small", "small"], "json": ["json"],
    "addProperty": ["object", "text", "any"], "setProperty": ["object", "text", "any"], "removeProperty": ["object", "text"],
    "coalesce": ["any", "any"], "if": ["bool", "any", "any"], "first": ["array"], "last": ["array"],
}
GIVES: dict[str, list[str]] = {
    "text": ["concat", "string", "toLower", "toUpper", "trim", "substring", "replace", "join", "formatDateTime", "addToTime",
             "subtractFromTime", "addHours", "startOfDay", "encodeUriComponent", "decodeUriComponent", "coalesce", "if", "first"],
    "stamp": ["addSeconds", "addMinutes", "addDays", "startOfHour", "startOfMonth", "addToTime"],
    "whole": ["length", "indexOf", "lastIndexOf", "int", "dayOfMonth", "dayOfWeek", "dayOfYear", "add", "sub", "mul", "min", "max"],
    "number": ["float", "add", "sub", "mul", "min", "max"],
    "bool": ["and", "or", "not", "equals", "greater", "greaterOrEquals", "less", "lessOrEquals", "empty", "startsWith", "endsWith", "contains"],
    "array": ["createArray", "split", "union", "intersection", "take", "skip", "sort", "reverse", "range"],
    "object": ["json", "addProperty", "setProperty", "removeProperty", "union"],
}
SMALL = ["0", "1", "2", "3", "-1", "5"]
WHOLE = [*SMALL, "12", "18446744073709551616", "triggerBody()?['count']", "variables('count')", "parameters('limit')", "iterationIndexes('Poll')"]
PLAIN: dict[str, list[str]] = {
    "text": ["''", "'a'", "'abc'", "'a,b'", "' B '", "'\u00e9'", "'7'", "'n'", "'title'", "triggerBody()['title']", "variables('text')",
             "outputs('Compose')", "items('Each')", "guid()", "workflow()['name']"],
    "digits": ["'7'", "'1.5'", "' 12 '", "'-3'", "'1e3'", "'x'"],
    "json": ["'[1, 2.0]'", "'{\"a\": 1}'", "'{\"b\": {\"c\": [null, true]}, \"a\": 1.5}'", "'\"text\"'", "'7'", "'{'"],
    "stamp": ["'2026-01-31T09:05:07Z'", "utcNow()", "'2024-02-29'", "'0001-01-01'", "'9999-12-31T23:59:59'", "'x'"],
    "layout": ["'yyyy-MM-dd'", "'o'", "'s'", "'h:mm tt'", "'dddd, d MMMM'", "'D'"],
    "unit": ["'Day'", "'months'", "'Year'", "'Hour'", "'x'"],
    "small": SMALL,
    "whole": WHOLE,
    "number": [*WHOLE, "1.5", "-0.5", "2.0", "triggerBody()?['ratio']", "float('nan')", "float('inf')", "json('NaN')", "json('NaN')"],
    "bool": ["true", "false"],
    "array": ["createArray()", "triggerBody()?['hosts']", "variables('rows')", "parameters('labels')", "json('[1, 2.0]')", "result('Try')",
              "json('[[2, 1], [1, 2]]')", "json('[{\"n\": 2}, {\"n\": 1}]')", "json('[NaN, 1]')", "json('[1, NaN, NaN]')"],
    "object": ["json('{}')", "json('{\"a\": 1}')", "triggerBody()", "body('Read')", "actions('Read')", "workflow()", "item()"],
}
KINDS = ["text", "whole", "number", "bool", "array", "object"]


def typed(kind: str, depth: int) -> str:
    """An expression made at random that gives a value of ``kind``, most of the time."""
    if RNG.random() < 0.1:
        kind = RNG.choice([*KINDS, "any"])
    if kind == "any":
        if RNG.random() < 0.1:
            return "null"
        kind = RNG.choice(KINDS)
    if depth == 0 or RNG.random() < 0.3 or kind not in GIVES:
        return RNG.choice(PLAIN[kind])
    pick = RNG.random()
    if pick < 0.08:
        return f"{typed('array', depth - 1)}{RNG.choice(['?', ''])}[{RNG.choice(SMALL)}]"
    if pick < 0.16:
        return f"{typed('object', depth - 1)}{RNG.choice(['?', '?', ''])}[{typed('text', 0)}]"
    name = RNG.choice(GIVES[kind])
    takes = ["object", "object"] if kind == "object" and name == "union" else TAKES[name]
    if RNG.random() < 0.08:
        takes = takes[: RNG.randint(0, len(takes))] + ["any"] * RNG.randint(0, 1)
    return f"{name}({', '.join(typed(taken, depth - 1) for taken in takes)})"


def nested_cases(out: Writer) -> None:
    for _ in range(60 * SCALE):
        text = nested(RNG.randint(1, 4))
        out.add(value_case([RNG.choice(["@", "@{", "x @{"]) + text + RNG.choice(["", "}", "} y"])], STATE))
    for _ in range(220 * SCALE):
        text = typed(RNG.choice([*KINDS, "any"]), RNG.randint(1, 5))
        out.add(value_case([RNG.choice(["@", "@", "@{"]) + text + RNG.choice(["", "", "}"])], STATE))


def a_number() -> Any:
    """A number made at random: whole ones of every size, floats of every magnitude."""
    pick = RNG.random()
    if pick < 0.25:
        return RNG.randint(-20, 20)
    if pick < 0.4:
        return RNG.choice([1, -1]) * RNG.getrandbits(RNG.choice([31, 53, 54, 63, 64, 65, 100, 1024, 1100]))
    if pick < 0.5:
        return RNG.choice([2**53, 2**53 + 1, 2**53 - 1, -(2**53) - 1, 2**63, 2**64 - 1, 10**22, 10**23, 2**1023, 2**1024, True, False])
    if pick < 0.6:
        return RNG.choice([0.0, -0.0, 0.1, 0.5, 1.5, 2.5, 1e15, 1e16, 1e17, 1e-4, 1e-5, 1e22, 1e23, 5e-324, 1.7976931348623157e308, 9007199254740992.0])
    if pick < 0.8:
        return RNG.uniform(-1000, 1000)
    number = float(f"{RNG.uniform(-10, 10)!r}e{RNG.randint(-320, 308)}")
    return number if math.isfinite(number) else 1e308  # a case is JSON, which has no infinity


SOUP = [
    "", "a", "abc", "\u00e9", "\u00df", "\u0130", "\u03a3", "\U0001f600", "e\u0301", "\ufb01", "\u01c5", " ", "\t", "\n", "\u00a0", "\u2003", "\u200b",
    "'", '"', "\\", "%", "%41", "%C3%A9", "%E2%82", "%F0%9F%98%80", "%ff", "%zz", "+", ",", ".", "0", "7", "_", "-", "x", "X", "e", "E",
    "inf", "nan", "0x", "0b", "0o", "1", "9", "\uff11", "\u0663", "\x00", "\x1f", "\x7f", "\x85", "\u3000", "{", "}", "[", "]", ":", "@",
]


def soup(most: int) -> str:
    return "".join(RNG.choice(SOUP) for _ in range(RNG.randint(0, most)))


JSON_SOUP = ["{", "}", "[", "]", ",", ":", '"', "\\", "a", "1", "0", "-", ".", "e", "E", "+", " ", "\n", "true", "false", "null", "NaN",
             "Infinity", "\\u00e9", "\\ud83d", "\\ude00", "\\n", "\\x", "\u00e9", "\t", "1.5", "1e5", '"a"', '"b": ', "[1, 2]", '{"a": 1}']
JSON_BASES = [
    JSON_VALID, '[1, -2.5e+3, 0.1, 1E5, 123456789012345678901234567890, -0, -0.0, 1e400]', '{"a": {"b": [{"c": null}, [], {}]}, "a": 1, "": ""}',
    '"\\ud83d\\ude00 \\u00e9 \\\\ \\/ \\b\\f\\n\\r\\t \\""', ' \t\r\n[ \n true , false , null \n] \n',
]


def json_text() -> str:
    pick = RNG.random()
    if pick < 0.4:
        return "".join(RNG.choice(JSON_SOUP) for _ in range(RNG.randint(1, 10)))
    base = RNG.choice(JSON_BASES)
    cut = RNG.randint(0, len(base))
    if pick < 0.6:
        return base[:cut] + base[cut + 1 :]
    if pick < 0.8:
        return base[:cut] + RNG.choice(JSON_SOUP) + base[cut:]
    return base[:cut] + RNG.choice(JSON_SOUP) + base[cut + RNG.randint(0, 3) :]


def a_condition(depth: int) -> Any:
    """A condition as the designer writes one, made at random, and often not one at all."""
    pick = RNG.random()
    if depth == 0 or pick < 0.2:
        return RNG.choice([True, False, "@true", "@false", "@equals(1, 1.0)", "@triggerBody()?['title']", "@null", 1, None, "true", [], {}])
    if pick < 0.45:
        return {RNG.choice(["and", "or", "And", "OR"]): RNG.choice([[a_condition(depth - 1) for _ in range(RNG.randint(0, 3))], 5, "ab", None, {"a": 1}])}
    if pick < 0.55:
        return {"not": a_condition(depth - 1)}
    name = RNG.choice(["equals", "greater", "less", "greaterOrEquals", "lessOrEquals", "contains", "startsWith", "endsWith", "empty", "length",
                       "concat", "coalesce", "nope", "ticks", "createArray", "EQUALS", "not", "and"])
    values = [RNG.choice([1, 1.0, 2, "a", "ab", "@triggerBody()?['count']", "@triggerBody()?['hosts']", "web01", None, True, "@item()", [1], {"a": 1}])
              for _ in range(RNG.choice([0, 1, 2, 2, 2, 3]))]
    found: dict[str, Any] = {name: RNG.choice([values, values, values, 5, "ab", {"a": 1, "b": 2}])}
    if RNG.random() < 0.1:
        found[RNG.choice(["equals", "or", "less"])] = [1, 2]
    return found


def generated_cases(out: Writer) -> None:
    def call(name: str, args: list[Any], state: dict[str, Any] = EMPTY_STATE) -> None:
        case = call_case(name, args, state)
        if case is not None:
            out.add(case)

    for _ in range(80 * SCALE):  # numbers of every size, through everything that takes one
        first, second = a_number(), a_number()
        name = RNG.choice(["add", "sub", "mul", "min", "max", "equals", "greater", "less", "greaterOrEquals", "lessOrEquals"])
        if name == "mul" and (isinstance(first, int) and abs(first) > 2**64) and (isinstance(second, int) and abs(second) > 2**64):
            second = RNG.randint(-9, 9)
        call(name, [first, second])
        call(RNG.choice(["string", "int", "float", "createArray", "concat", "length", "not", "range", "take"]), [first])
        out.add(value_case([first, f"@{{json('[{json.dumps(first)}, {json.dumps(second)}]')}}"], EMPTY_STATE))
    for _ in range(100 * SCALE):  # text of every kind, through everything that takes text
        text, other = soup(8), soup(3)
        name = RNG.choice(["int", "float", "toLower", "toUpper", "trim", "length", "encodeUriComponent", "decodeUriComponent", "json", "string",
                           "first", "last", "reverse", "formatDateTime", "empty"])
        call(name, [text])
        name = RNG.choice(["split", "indexOf", "lastIndexOf", "startsWith", "endsWith", "contains", "concat", "replace", "take", "skip",
                           "substring", "join", "equals", "less", "greater", "int", "union", "intersection"])
        if name in ("take", "skip", "substring"):
            call(name, [text, RNG.randint(-3, 9), *([RNG.randint(-2, 9)] if name == "substring" and RNG.random() < 0.6 else [])])
        elif name == "replace":
            call(name, [text, other, soup(2)])
        elif name == "join":
            call(name, [[text, other, soup(2)], soup(1)])
        elif name == "int":
            call(name, [text, RNG.choice([0, 2, 8, 10, 16, 36])])
        else:
            call(name, [text, other])
    for _ in range(60 * SCALE):
        call("json", [json_text()])
    for _ in range(60 * SCALE):  # text holding expressions, each written as interpolation writes its value
        parts = [RNG.choice(["", "x", " ", "@", "@@", "{", "}", "\u00e9", "'"]) + "@{" + typed("any", RNG.randint(0, 2)) + "}" for _ in range(RNG.randint(1, 3))]
        out.add(value_case(["".join(parts) + RNG.choice(["", " end", "@", "@{"])], STATE))
    for _ in range(4 * SCALE):
        out.add(value_case([a_condition(3) for _ in range(12)], STATE, "condition"))


def value_cases(out: Writer) -> None:
    def call(name: str, args: list[Any], state: dict[str, Any] = EMPTY_STATE) -> None:
        case = call_case(name, args, state)
        if case is not None:
            out.add(case)

    for text in INT_TEXTS:
        out.add(value_case([f"@int({quoted(text)})", f"@int({quoted(text)}, 16)"], EMPTY_STATE))
    for base in (0, 2, 8, 10, 16, 36, 1, 37, -1, True, "10", 1.0, None, 2**70):
        for text in ("10", "0x1f", "0b11", "0o17", "z", "1_0", "0_0", "08", "0", "00", " -0X_1F ", "0x", "0b2", ""):
            call("int", [text, base])
    for text in FLOAT_TEXTS:
        out.add(value_case([f"@float({quoted(text)})", f"@string(float({quoted(text)}))"], EMPTY_STATE))
    for number in (1e22, 1e21, 123456789.123456789, 1e16, 1e15, 0.0001, 0.00001, 5e-324, 1.0, 100.0, -0.0, 2.0**53, 1e100):
        out.add(value_case([number, f"@string(float('{number!r}'))", f"@{{mul({number!r}, 1)}}", f"@int(float('{number!r}'))"], EMPTY_STATE))
    for text in JSON_TEXTS:
        call("json", [text])
    for cut in range(0, len(JSON_VALID) + 1, 1 if MORE else 3):
        call("json", [JSON_VALID[:cut]])
        if MORE:
            call("json", [JSON_VALID[:cut] + "\n" + JSON_VALID[cut:]])
            call("json", [JSON_VALID[:cut] + "#" + JSON_VALID[cut:]])
    for stamp in STAMPS:
        call("formatDateTime", [stamp])
    for layout in LAYOUTS:
        call("formatDateTime", ["2026-01-31T09:05:07.123456Z", layout])
        call("formatDateTime", ["1999-12-05T23:00:00.000100Z", layout])
    for odd in (None, True, 1, 1.5, [], ["o"], {"o": 1}, {}, ["a", "b"]):
        call("formatDateTime", ["2026-01-31T09:05:07Z", odd])
        call("utcNow", [odd], STATE)
        call("guid", [odd], STATE)
    for unit in ("Second", "Minute", "Hour", "Day", "Week", "Month", "Year", "months", "YEARS", "Weeks", "s", "", "decade", None, 1, []):
        for amount in (0, 1, -1, 13, -13, 100, 366, 10**6, -(10**6), 10**9, 10**12, 2**31, 2**63, 2**70, -(2**70), True, 1.5, "1", None):
            if MORE or RNG.random() < 0.3:
                call("addToTime", ["2024-01-31T09:05:07Z", amount, unit, "s"])
    for stamp in ("2024-02-29T00:00:00Z", "2023-12-31T23:59:59.999999Z", "0001-01-01", "9999-12-31T23:59:59"):
        for name in ("addDays", "addHours", "addMinutes", "addSeconds", "startOfDay", "startOfHour", "startOfMonth", "dayOfWeek", "dayOfYear", "dayOfMonth"):
            for amount in (1, -1, 400):
                call(name, [stamp, amount] if name.startswith("add") else [stamp])
        call("subtractFromTime", [stamp, 1, "Month"])
        call("subtractFromTime", [stamp, -14, "month", "u"])
    for text in TEXTS:
        out.add(value_case([text], STATE))
    out.add(value_case(["@guid()", "@guid('N')", "@guid(1)", "@guid('b')", "@guid('x')", "@guid('P')", "@guid('d')"], EMPTY_STATE))
    out.add(value_case([{"a": ["@add(1, 2)", 3, {"b": "@{null}", "c": None}], "@x": "@@y"}, [1, 1.5, True, None, "x"], 5, None, 1.0], EMPTY_STATE))
    out.add(value_case(["@utcNow()", "@triggerBody()", "@workflow()", "@item()", "@result('x')", "@parameters('x')"], EMPTY_STATE))
    out.add(value_case(CONDITIONS, STATE, "condition"))
    for value in [*POOL, 1e300, [1.5, [None, {"a": "\u00e9\U0001f600"}]], {"k": {"z": 1, "a": [True]}}]:
        out.add({"kind": "as_text", "value": value, "want": as_text(value)})
    sort_cases(out)
    banded_cases(out)
    nested_cases(out)
    generated_cases(out)


# Timestamps -------------------------------------------------------------------------------


def iso(moment: datetime) -> dict[str, Any]:
    return {"iso": moment.isoformat()}


def timestamp_cases(out: Writer) -> None:
    stamps: list[Any] = [*STAMPS, None, 20260131, True, 1.5, [], {}]
    bases = ["2026-01-31T09:05:07.123456+01:30", "20260131T090507Z", "2026-W05-6T09:05", "2026W056"]
    marks = " T-:.,+ZW09x\u00e9"
    for base in bases:
        for cut in range(len(base) + 1):
            stamps.append(base[:cut])
            if MORE:
                for mark in marks:
                    stamps.append(base[:cut] + mark + base[cut + 1 :])
                    stamps.append(base[:cut] + mark + base[cut:])
        if not MORE:
            for _ in range(30):
                cut = RNG.randint(0, len(base))
                stamps.append(base[:cut] + RNG.choice(marks) + base[cut + RNG.randint(0, 1) :])
    for stamp in stamps:
        out.add({"kind": "timestamp_parse", "value": stamp, "want": attempt(lambda stamp=stamp: iso(timestamps.parse_timestamp(stamp)))})
    moments = [
        "2026-01-31T09:05:07.123456+00:00", "1999-12-05T23:00:00.000100+00:00", "2024-02-29T12:00:00+00:00",
        "0001-01-01T00:00:00+00:00", "9999-12-31T23:59:59.999999+00:00",
    ]
    for _ in range(4 * SCALE):
        year, month = RNG.choice([1, 2, 1600, 1900, 1999, 2000, 2024, 2026, 2100, 9998, 9999]), RNG.randint(1, 12)
        day = RNG.choice([1, 15, 28, calendar.monthrange(year, month)[1]])
        moments.append(datetime(year, month, day, RNG.randint(0, 23), RNG.randint(0, 59), RNG.randint(0, 59),
                                RNG.choice([0, 0, 1, 500000, 999999, RNG.randint(0, 999999)]), tzinfo=UTC).isoformat())
    layouts = list(LAYOUTS)
    for _ in range(60 * SCALE):
        layouts.append("".join(RNG.choice("yMdHhmsfFtzK'\"\\ :-/TZx%g\u00e9") for _ in range(RNG.randint(1, 12))))
    for layout in layouts:
        for moment in moments if MORE else RNG.sample(moments, 2):
            parsed = datetime.fromisoformat(moment)
            out.add({"kind": "timestamp_format", "moment": moment, "layout": layout,
                     "want": attempt(lambda parsed=parsed, layout=layout: {"text": timestamps.format_timestamp(parsed, layout)})})
    units = ["Second", "Seconds", "minute", "MINUTES", "Hour", "Day", "days", "Week", "Month", "months", "Year", "YEARS", "s", "ss", "", "Fortnight", "\u0130"]
    amounts: list[Any] = [
        0, 1, -1, 2, 11, 12, 13, -13, 25, 59, 366, 1000, -1000, 8000, -2026, -2025, 7974, 10**6, 4 * 10**6, 10**9, 10**12,
        2**31, 2**70, -(2**70), True, 1.5, "1", None,
    ]
    for moment in moments:
        parsed = datetime.fromisoformat(moment)
        for unit in units:
            for amount in amounts:
                if MORE or RNG.random() < 0.12:
                    out.add({"kind": "timestamp_shift", "moment": moment, "amount": amount, "unit": unit,
                             "want": attempt(lambda parsed=parsed, amount=amount, unit=unit: iso(timestamps.shift(parsed, amount, unit)))})
        for unit in ("hour", "day", "month", "year", ""):
            out.add({"kind": "timestamp_start", "moment": moment, "unit": unit, "want": iso(timestamps.start_of(parsed, unit))})


# Simulation -------------------------------------------------------------------------------

# A definition that goes through every kind of action the simulator runs, and most of the
# functions the evaluator models, with a trigger body and the result of its one call out.
RICH_TRIGGER = {
    "id": 42, "incident": {"title": "Phish reported"}, "hosts": ["web01", "web02", "db01"], "count": 3, "ratio": 2.5,
    "when": "2026-01-30T22:15:00Z", "name": "Z\u00fcrich",
}
RICH_READ = {"status": "Succeeded", "outputs": {"statusCode": 200, "body": {"title": "Phish reported", "hosts": ["web01", "web02"]}}}
RICH_SEND = {"status": "Failed", "outputs": {"statusCode": 502}}
RICH_MOCKS = {"Call": [RICH_READ], "Send": [RICH_SEND]}


def after(*names: str) -> dict[str, list[str]]:
    return {name: ["Succeeded"] for name in names}


def variable(name: str, kind: str, value: Any) -> dict[str, Any]:
    return {"type": "InitializeVariable", "inputs": {"variables": [{"name": name, "type": kind, "value": value}]}}


RICH_ACTIONS: dict[str, Any] = {
    "Init_total": {**variable("total", "integer", 0), "runAfter": {}},
    "Init_names": {**variable("names", "array", []), "runAfter": after("Init_total")},
    "Init_text": {**variable("text", "string", "start"), "runAfter": after("Init_names")},
    "Numbers": {"type": "Compose", "runAfter": after("Init_text"), "inputs": {
        "add": "@add(triggerBody()?['count'], 1)", "add_float": "@add(1, 1.5)", "sub": "@sub(7, 2)", "sub_float": "@sub(7.0, 2)",
        "mul": "@mul(triggerBody()?['ratio'], 2)", "mul_whole": "@mul(3, 4)", "max": "@max(1, 2.5, 2)",
        "min": "@min(createArray(4, 2, 9))", "string_of_float": "@string(1.0)", "string_of_whole": "@string(10)",
        "int_of_text": "@int('42')", "float_of_text": "@float('1.50')", "range": "@range(1, 3)",
        "len": "@length(triggerBody()?['hosts'])", "text": "@{add(1, 1)} and @{mul(1.0, 4)} and @{sub(0.5, 0.25)}",
        "bool": "@and(greater(3, 2), not(equals('a', 'A')), or(false, true))",
        "compare": "@createArray(less(1, 2), lessOrEquals(2, 2), greaterOrEquals(1.5, 2), equals(1, 1.0))",
        "coalesce": "@coalesce(null, triggerBody()?['none'], 'x')", "if": "@if(equals(1, 1.0), 'same', 'different')"}},
    "Strings": {"type": "Compose", "runAfter": after("Numbers"), "inputs": {
        "upper": "@toUpper(triggerBody()?['name'])", "lower": "@toLower('ABC')", "sub": "@substring('abcdef', 1, 3)",
        "replace": "@replace('a-b-c', '-', '+')", "split": "@split('a,b,c', ',')", "join": "@join(triggerBody()?['hosts'], '; ')",
        "concat": "@concat('x', 'y', string(3))", "index": "@indexOf('hello', 'l')", "last": "@lastIndexOf('hello', 'l')",
        "starts": "@startsWith('hello', 'he')", "ends": "@endsWith('hello', 'LO')", "contains": "@contains('hello', 'ell')",
        "contains_item": "@contains(triggerBody()?['hosts'], 'db01')", "trim": "@trim('  x  ')",
        "reverse": "@reverse(createArray(1, 2, 3))", "sort": "@sort(createArray(3, 1, 2))",
        "uri": "@encodeUriComponent('a b&c/d \u00e9')", "decoded": "@decodeUriComponent('a%20b%26c')",
        "json": "@json('{\"a\": [1, 2.0]}')", "first": "@first(triggerBody()?['hosts'])", "last_item": "@last(triggerBody()?['hosts'])",
        "take": "@take(triggerBody()?['hosts'], 2)", "skip": "@skip(triggerBody()?['hosts'], 1)",
        "union": "@union(createArray(1, 2), createArray(2, 3))", "intersection": "@intersection(createArray(1, 2), createArray(2, 3))",
        "empty": "@empty(createArray())", "escaped": "@@not-an-expression and @{'it''s'}",
        "set": "@setProperty(json('{\"a\": 1}'), 'b', 2)", "added": "@addProperty(json('{\"a\": 1}'), 'c', createArray())",
        "removed": "@removeProperty(json('{\"a\": 1, \"b\": 2}'), 'a')"}},
    "Dates": {"type": "Compose", "runAfter": after("Strings"), "inputs": {
        "formatted": "@formatDateTime(triggerBody()?['when'], 'yyyy-MM-dd HH:mm')",
        "long": "@formatDateTime(triggerBody()?['when'], 'dddd, d MMMM yyyy h:mm tt')",
        "now": "@utcNow()", "now_short": "@utcNow('yyyy-MM-dd')", "tomorrow": "@addDays(utcNow(), 1, 'yyyy-MM-dd')",
        "earlier": "@addHours(triggerBody()?['when'], -30)", "minutes": "@addMinutes(utcNow(), 90, 's')",
        "seconds": "@addSeconds(utcNow(), -1)", "next_month": "@addToTime(utcNow(), 1, 'Month', 'yyyy-MM-dd')",
        "last_year": "@subtractFromTime(utcNow(), 1, 'Year', 'u')", "day_start": "@startOfDay(triggerBody()?['when'])",
        "hour_start": "@startOfHour(utcNow(), 'r')", "month_start": "@startOfMonth(utcNow(), 'yyyy-MM-dd')",
        "day_of_week": "@dayOfWeek(utcNow())", "day_of_month": "@dayOfMonth(utcNow())", "day_of_year": "@dayOfYear(utcNow())",
        "guid": "@guid()", "workflow": "@workflow()?['name']"}},
    "Call": {"type": "Http", "runAfter": after("Dates"), "inputs": {
        "method": "GET", "uri": "https://api.corp.example/incidents/@{triggerBody()?['id']}", "headers": {"x-limit": "@{parameters('limit')}"}}},
    "Each": {"type": "Foreach", "foreach": "@body('Call')?['hosts']", "runAfter": after("Call"),
             "runtimeConfiguration": {"concurrency": {"repetitions": 1}},
             "actions": {
                 "Is_web": {"type": "If", "expression": {"and": [{"startsWith": ["@item()", "web"]}]},
                            "actions": {"Add_name": {"type": "AppendToArrayVariable", "inputs": {"name": "names", "value": "@toUpper(items('Each'))"}}},
                            "else": {"actions": {"Note": {"type": "Compose", "inputs": "@concat('not a web host: ', item())"}}}},
                 "Count": {"type": "IncrementVariable", "inputs": {"name": "total", "value": 2}, "runAfter": after("Is_web")},
                 "More_text": {"type": "AppendToStringVariable", "inputs": {"name": "text", "value": "@{concat(',', item())}"}, "runAfter": after("Count")}}},
    "Poll": {"type": "Until", "expression": "@greaterOrEquals(variables('total'), 7)", "limit": {"count": 5, "timeout": "PT1H"},
             "runAfter": after("Each"),
             "actions": {"Step": {"type": "IncrementVariable", "inputs": {"name": "total"}},
                         "Pass": {"type": "Compose", "inputs": "@iterationIndexes('Poll')", "runAfter": after("Step")}}},
    "Route": {"type": "Switch", "expression": "@length(variables('names'))", "runAfter": after("Poll"),
              "cases": {"None": {"case": 0, "actions": {"Nothing": {"type": "Compose", "inputs": "none"}}},
                        "Two": {"case": 2, "actions": {"Pair": {"type": "Compose", "inputs": "@join(variables('names'), '+')"}}}},
              "default": {"actions": {"Many": {"type": "Compose", "inputs": "@variables('names')"}}}},
    "Try": {"type": "Scope", "runAfter": after("Route"),
            "actions": {"Parse": {"type": "ParseJson", "inputs": {"content": "@string(body('Call'))"}},
                        "Keep": {"type": "Query", "runAfter": after("Parse"),
                                 "inputs": {"from": "@body('Parse')?['hosts']", "where": "@not(equals(item(), 'web01'))"}},
                        "Pick": {"type": "Select", "runAfter": after("Keep"),
                                 "inputs": {"from": "@body('Keep')", "select": {"host": "@item()", "length": "@length(item())"}}},
                        "Pause": {"type": "Wait", "runAfter": after("Pick"), "inputs": {"interval": {"count": 1, "unit": "Second"}}},
                        "Send": {"type": "Http", "runAfter": after("Pause"), "inputs": {"method": "POST", "body": "@body('Pick')"}},
                        "Unreached": {"type": "Compose", "runAfter": after("Send"), "inputs": "skipped"}}},
    "Catch": {"type": "Compose", "runAfter": {"Try": ["Failed", "TimedOut"]}, "inputs": "@result('Try')"},
    "Reset": {"type": "SetVariable", "runAfter": {"Catch": ["Succeeded", "Skipped"]}, "inputs": {"name": "text", "value": "@{variables('text')}!"}},
    "Down": {"type": "DecrementVariable", "runAfter": after("Reset"), "inputs": {"name": "total", "value": 3}},
    "Summary": {"type": "Compose", "runAfter": after("Down"), "inputs": {
        "total": "@variables('total')", "names": "@variables('names')", "text": "@variables('text')",
        "labels": "@parameters('labels')", "call": "@actions('Call')?['status']", "poll": "@outputs('Pass')"}},
    "Stop": {"type": "Terminate", "runAfter": after("Summary"), "inputs": {"runStatus": "Cancelled"}},
    "Never": {"type": "Compose", "runAfter": after("Stop"), "inputs": "not reached"},
}
RICH = json.dumps({"definition": {
    "$schema": "https://schema.management.azure.com/providers/Microsoft.Logic/schemas/2016-06-01/workflowdefinition.json#",
    "contentVersion": "1.0.0.0",
    "parameters": {"limit": {"type": "Int", "defaultValue": 2}, "labels": {"type": "Array", "defaultValue": ["a", "b"]}},
    "triggers": {"manual": {"type": "Request", "kind": "Http"}},
    "actions": RICH_ACTIONS,
}})


def simulate_case(text: str, name: str, options: dict[str, Any]) -> dict[str, Any]:
    case: dict[str, Any] = {"kind": "simulate", "text": text, "name": name, **options}

    def run() -> dict[str, Any]:
        document = parse_document(text, default_name=name)
        now = options.get("now")
        result = simulate(
            document,
            trigger=copy(options.get("trigger")),
            parameters=copy(options.get("parameters")),
            mocks=copy(options.get("mocks")),
            now=timestamps.parse_timestamp(now) if now else None,
        )
        return {
            "workflow": result.workflow,
            "status": result.status,
            "steps": [[s.action, s.type, s.status, shown(s.inputs), shown(s.outputs)] for s in result.steps],
        }

    case["want"] = attempt(run)
    case["parameter_values"] = attempt(lambda: shown(parameter_values(parse_document(text, default_name=name))))
    return case


def bare(actions: dict[str, Any], **more: Any) -> str:
    return json.dumps({"triggers": {"manual": {"type": "Request"}}, "actions": actions, **more})


STATUSES = ["Succeeded", "Failed", "Skipped", "TimedOut"]
VALUES = [
    "@variables('n')", "@add(variables('n'), 1)", "@length(variables('rows'))", "@triggerBody()?['count']", "@item()", "x@{variables('n')}",
    "@variables('rows')", "@coalesce(triggerBody()?['none'], 'd')", "@concat('a', string(variables('n')))", 1, "text", None,
    "@actions('A0')?['status']", "@result('A1')", "@body('A0')", "@outputs('A2')", "@length(null)", "@guid()", "@utcNow('s')",
]


def random_action(depth: int, names: list[str]) -> dict[str, Any]:
    kinds = ["Compose", "Compose", "Http", "Http", "SetVariable", "AppendToArrayVariable", "IncrementVariable", "Query", "Select", "Wait"]
    if depth < 3:
        kinds += ["If", "Switch", "Scope", "Foreach", "Until", "Terminate"]
    kind = RNG.choice(kinds)
    action: dict[str, Any] = {"type": RNG.choice([kind, kind.lower(), kind.upper()]) if RNG.random() < 0.2 else kind}
    if kind == "Compose":
        action["inputs"] = RNG.choice([*VALUES, {"k": RNG.choice(VALUES)}, [RNG.choice(VALUES)]])
    elif kind == "Http":
        action["inputs"] = {"uri": RNG.choice(VALUES), "method": "GET"}
    elif kind == "SetVariable":
        action["inputs"] = {"name": RNG.choice(["n", "rows", "text", "nope"]), "value": RNG.choice(VALUES)}
    elif kind == "AppendToArrayVariable":
        action["inputs"] = {"name": RNG.choice(["rows", "rows", "n"]), "value": RNG.choice(VALUES)}
    elif kind == "IncrementVariable":
        action["type"] = RNG.choice(["IncrementVariable", "DecrementVariable"])
        action["inputs"] = {"name": RNG.choice(["n", "n", "text"])}
        if RNG.random() < 0.6:
            action["inputs"]["value"] = RNG.choice([1, 2, 1.5, True, "x", None, "@variables('n')"])
    elif kind == "Query":
        action["inputs"] = {
            "from": RNG.choice(["@variables('rows')", "@createArray(1, 2, 3)", "@triggerBody()?['hosts']", "x"]),
            "where": RNG.choice(["@greater(item(), 1)", "@true", "@equals(item(), 'web01')", {"not": {"equals": ["@item()", 2]}}, "@item()"]),
        }
    elif kind == "Select":
        action["inputs"] = {
            "from": RNG.choice(["@variables('rows')", "@createArray(1, 2)", None]),
            "select": RNG.choice([{"v": "@item()"}, "@item()", "@{item()}!", ["@item()", 1]]),
        }
    elif kind == "Terminate":
        action["inputs"] = RNG.choice([
            {"runStatus": "Failed"}, {"runStatus": "Cancelled"}, {"runStatus": "Succeeded"}, {}, None, {"runStatus": 0},
            {"runStatus": "@variables('text')"},
        ])
    elif kind == "If":
        action["expression"] = RNG.choice([
            "@greater(variables('n'), 1)", {"and": [{"equals": ["@variables('n')", 0]}]}, "@true", "@false", "@variables('n')", {"or": []},
        ])
        action["actions"] = random_actions(depth + 1, names)
        if RNG.random() < 0.7:
            action["else"] = {"actions": random_actions(depth + 1, names)}
    elif kind == "Switch":
        action["expression"] = RNG.choice(["@variables('n')", "@triggerBody()?['kind']", 1, "@string(variables('n'))"])
        action["cases"] = {
            f"c{index}": {"case": RNG.choice([0, 1, 1.0, "1", "mde", True, None]), "actions": random_actions(depth + 1, names)}
            for index in range(RNG.randint(0, 3))
        }
        if RNG.random() < 0.6:
            action["default"] = {"actions": random_actions(depth + 1, names)}
    elif kind == "Scope":
        action["actions"] = random_actions(depth + 1, names)
    elif kind == "Foreach":
        action["foreach"] = RNG.choice(["@createArray(1, 2)", "@variables('rows')", "@triggerBody()?['hosts']", "@createArray()", "@null", [1, 2]])
        action["actions"] = random_actions(depth + 1, names)
    elif kind == "Until":
        action["expression"] = RNG.choice(["@greater(variables('n'), 2)", "@true", "@false", {"equals": ["@iterationIndexes('x')", 1]}])
        action["limit"] = {"count": RNG.choice([1, 2, 3, 0, "@add(1, 1)", True, 1.0, None])}
        action["actions"] = random_actions(depth + 1, names)
    return action


def random_actions(depth: int, names: list[str]) -> dict[str, Any]:
    actions: dict[str, Any] = {}
    own: list[str] = []
    for _ in range(RNG.randint(0 if depth else 2, 3 if depth else 5)):
        name = f"A{len(names)}"
        names.append(name)
        action = random_action(depth, names)
        if own and RNG.random() < 0.75:
            run_after: dict[str, Any] = {}
            for before in RNG.sample(own, RNG.randint(1, min(2, len(own)))):
                statuses = RNG.sample(STATUSES, RNG.randint(0, 3))
                run_after[before] = [RNG.choice([s, s.lower(), s.upper()]) for s in statuses]
            if RNG.random() < 0.08:
                run_after[RNG.choice(names)] = ["Succeeded"]
            action["runAfter"] = run_after
        own.append(name)
        actions[name] = action
    if RNG.random() < 0.1:
        actions["notAnAction"] = RNG.choice([1, "x", None, []])
    return actions


def random_workflow() -> tuple[str, dict[str, Any]]:
    names: list[str] = []
    actions: dict[str, Any] = {
        "Init": {"type": "InitializeVariable", "inputs": {"variables": [
            {"name": "n", "type": "integer", "value": RNG.choice([0, 1, 2])}, {"name": "rows", "type": "Array"},
            {"name": "text", "type": "string", "value": "t"}, {"name": "flag", "type": "boolean"}, {"name": "o", "type": "object"},
            {"name": "f", "type": "Float"}, {"name": "u", "type": "unknown"}]}},
    }
    body = random_actions(0, names)
    first = next(iter(body), None)
    for name, action in body.items():
        if isinstance(action, dict) and (name == first or RNG.random() < 0.3):
            action.setdefault("runAfter", {})["Init"] = ["Succeeded"]
    actions.update(body)
    mocks: dict[str, Any] = {}
    for name in names:
        if RNG.random() < 0.45:
            results = []
            for _ in range(RNG.randint(1, 3)):
                result: dict[str, Any] = {}
                if RNG.random() < 0.8:
                    result["status"] = RNG.choice([*STATUSES, "succeeded", "FAILED", "timedout", "Succeeded", "Succeeded"])
                if RNG.random() < 0.6:
                    result["outputs"] = RNG.choice([{"body": {"a": 1}}, {"body": [1, 2]}, "text", None, {"statusCode": 500}, [3, 4]])
                results.append(result)
            mocks[name] = results
    options = {
        "trigger": RNG.choice([{"count": 2, "hosts": ["web01", "web02"], "kind": "mde"}, None, {"count": 0}]),
        "mocks": mocks,
        "now": RNG.choice(["2026-01-31T09:00:00Z", None, "2026-01-31T09:00:00Z"]),
        "parameters": RNG.choice([None, {}, {"p": 1}]),
    }
    return bare(actions, parameters={"p": {"type": "Int", "defaultValue": 5}, "q": {"type": "String"}}), options


def compose(inputs: Any = None, **more: Any) -> dict[str, Any]:
    return {"type": "Compose", "inputs": inputs, **more}


def append(name: str, value: Any, **more: Any) -> dict[str, Any]:
    return {"type": "AppendToArrayVariable", "inputs": {"name": name, "value": value}, **more}


def variables(*entries: Any) -> dict[str, Any]:
    return {"type": "InitializeVariable", "inputs": {"variables": list(entries)}}


HAND: list[tuple[dict[str, Any], dict[str, Any]]] = [
    ({"A": compose(1, runAfter=after("B")), "B": compose(1, runAfter=after("A")), "C": {"type": "Compose"}}, {}),
    ({"S": {"type": "Scope", "actions": {"A": {"type": "Compose", "runAfter": {"B": []}}, "B": {"type": "Compose", "runAfter": {"A": []}}}}}, {}),
    ({"": compose("@length(null)")}, {}),
    ({"": {"type": "Scope", "actions": {"": {"type": "Mystery"}}}}, {}),
    ({"S": {"type": "Scope", "actions": {"": compose("@length(null)")}}}, {}),
    ({"A": {"type": "Http"}}, {"mocks": {"A": []}}),
    ({"A": {"type": "Http"}}, {"mocks": {"A": [{"status": None}]}}),
    ({"A": {"type": "Http"}}, {"mocks": {"A": [{"status": 1}]}}),
    ({"A": {"type": "Http"}}, {"mocks": {"A": [{"status": "skipped", "outputs": 1}]}}),
    ({"A": {"type": 5}}, {}), ({"A": {"type": None}}, {}), ({"A": {"type": ""}}, {}), ({"A": {"type": ["x"]}}, {}), ({"A": {"type": True}}, {}),
    ({"A": {"type": "ApiConnectionWebhook", "inputs": {"host": "@x(", "path": "@{1}"}}}, {"mocks": {"A": [{}]}}),
    ({"A": {"type": "ApiConnection", "inputs": "@add(1, 1)"}}, {"mocks": {"A": [{}]}}),
    ({"A": {"type": "Http", "inputs": {"uri": "@length(null)"}}}, {"mocks": {"A": [{}]}}),
    ({"T": {"type": "Terminate", "inputs": {"runStatus": "@concat('Can', 'celled')", "x": "@length(null)"}}}, {}),
    ({"S": {"type": "Foreach", "foreach": "@createArray(1, 2, 3)", "actions": {
        "I": {"type": "If", "expression": "@equals(item(), 2)", "actions": {"T": {"type": "Terminate", "inputs": {"runStatus": "Succeeded"}}}}}},
      "N": {"type": "Compose", "runAfter": after("S")}}, {}),
    ({"V": variables({"name": "rows", "type": "array"}, {"name": "copy", "type": "array", "value": "@variables('rows')"}),
      "A": append("rows", 1, runAfter=after("V")),
      "C": compose({"rows": "@variables('rows')", "copy": "@variables('copy')"}, runAfter=after("A")),
      "B": append("copy", "@variables('rows')", runAfter=after("C")),
      "D": compose("@variables('rows')", runAfter=after("B")),
      "E": compose("@equals(variables('rows'), variables('copy'))", runAfter=after("D"))}, {}),
    ({"V": variables({"name": "rows", "type": "array", "value": "@parameters('labels')"}),
      "A": append("rows", "z", runAfter=after("V")),
      "C": compose("@parameters('labels')", runAfter=after("A"))}, {"parameters": {"labels": ["a"]}}),
    ({"V": {**variables({"name": "rows", "type": "array", "value": "@body('M')"}), "runAfter": after("M")},
      "M": {"type": "Http"},
      "L": {"type": "Foreach", "foreach": "@createArray(1, 2)", "runAfter": after("V"), "actions": {
          "A": append("rows", "@item()"),
          "M2": {"type": "Http", "inputs": "@body('M')", "runAfter": after("A")}}},
      "C": compose("@body('M')", runAfter=after("L"))}, {"mocks": {"M": [{"outputs": {"body": [0]}}], "M2": [{"outputs": "@not evaluated"}]}}),
    ({"V": variables({"name": "rows", "type": "array"}, {"name": "rows", "type": "string"}, {"type": "integer"}, "junk", {"name": 5, "value": 1}),
      "C": compose(["@variables('rows')", "@variables('')", "@variables('5')"], runAfter=after("V"))}, {}),
    ({"V": variables({"name": "a", "type": "array"}), "A": append("a", "@variables('a')", runAfter=after("V")),
      "L": compose("@length(variables('a'))", runAfter=after("A"))}, {}),
    ({"V": variables({"name": "a", "type": "array"}), "A": append("a", "@variables('a')", runAfter=after("V")),
      "L": compose("@string(variables('a'))", runAfter=after("A"))}, {}),
    ({"V": variables({"name": "a", "type": "array"}), "A": append("a", "@variables('a')", runAfter=after("V")),
      "L": compose("@{variables('a')}", runAfter=after("A"))}, {}),
    ({"V": variables({"name": "a", "type": "array"}, {"name": "b", "type": "array"}),
      "A": append("a", "@variables('a')", runAfter=after("V")), "B": append("b", "@variables('b')", runAfter=after("A")),
      "L": compose("@concat('x', variables('a'))", runAfter=after("B"))}, {}),
    # An object that holds the list it is in, and lists that hold themselves, compared.
    ({"V": variables({"name": "a", "type": "array"}), "A": append("a", "@setProperty(json('{}'), 'x', variables('a'))", runAfter=after("V")),
      "C": compose("@first(variables('a'))", runAfter=after("A"))}, {}),
    ({"V": variables({"name": "a", "type": "array"}), "A": append("a", "@setProperty(json('{}'), 'x', variables('a'))", runAfter=after("V")),
      "C": compose("@int(first(variables('a')))", runAfter=after("A"))}, {}),
    ({"V": variables({"name": "a", "type": "array"}), "A": append("a", "@variables('a')", runAfter=after("V")),
      "C": compose("@equals(variables('a'), variables('a'))", runAfter=after("A")),
      "D": compose("@contains(variables('a'), variables('a'))", runAfter=after("C")),
      "E": compose("@length(union(variables('a'), variables('a')))", runAfter=after("D")),
      "F": compose("@length(sort(variables('a')))", runAfter=after("E")),
      "G": compose("@equals(first(variables('a')), variables('a'))", runAfter=after("F")),
      "H": compose("@length(intersection(variables('a'), variables('a')))", runAfter=after("G")),
      "I": compose("@lessOrEquals(variables('a'), variables('a'))", runAfter=after("H"))}, {}),
    *[({"V": variables({"name": "a", "type": "array"}, {"name": "b", "type": "array"}),
        "A": append("a", "@variables('a')", runAfter=after("V")), "B": append("b", "@variables('b')", runAfter=after("A")),
        "C": compose(compared, runAfter=after("B"))}, {})
      for compared in (
          "@equals(variables('a'), variables('b'))", "@less(variables('a'), variables('b'))",
          "@contains(createArray(variables('a')), variables('b'))", "@length(union(variables('a'), variables('b')))",
          "@sort(createArray(variables('a'), variables('b')))", "@max(variables('a'), variables('b'))",
          "@intersection(variables('a'), variables('b'))", "@greaterOrEquals(createArray(variables('a')), createArray(variables('b')))")],
    # A float that is not a number, kept in a variable and met again.
    ({"V": variables({"name": "f", "type": "array"}), "A": append("f", "@float('nan')", runAfter=after("V")),
      "C": compose(["@equals(variables('f'), variables('f'))", "@equals(first(variables('f')), first(variables('f')))",
                    "@length(union(variables('f'), variables('f')))", "@sort(variables('f'))"], runAfter=after("A"))}, {}),
    # A fault in each value an action reads names the action.
    ({"P": {"type": "ParseJson", "inputs": {"content": "@length(null)"}}}, {}),
    ({"Q": {"type": "Select", "inputs": {"from": "@createArray(1)", "select": "@length(null)"}}}, {}),
    ({"Q": {"type": "Select", "inputs": {"from": "@length(null)", "select": 1}}}, {}),
    ({"Q": {"type": "Query", "inputs": {"from": "@createArray(1)", "where": "@length(null)"}}}, {}),
    ({"U": {"type": "Until", "expression": "@true", "limit": {"count": "@length(null)"}}}, {}),
    ({"U": {"type": "Until", "expression": "@length(null)", "limit": {"count": 2}, "actions": {}}}, {}),
    ({"V": variables({"name": "x", "type": "integer", "value": "@length(null)"})}, {}),
    ({"S": {"type": "Switch", "expression": "@length(null)", "cases": {}}}, {}),
    ({"F": {"type": "Foreach", "foreach": "@length(null)", "actions": {}}}, {}),
    ({"V": variables({"name": "n", "type": "integer", "value": 2**1100}),
      "I": {"type": "IncrementVariable", "inputs": {"name": "n", "value": "@length(null)"}, "runAfter": after("V")}}, {}),
    ({"V": variables({"name": "n", "type": "integer", "value": 2**1100}),
      "I": {"type": "IncrementVariable", "inputs": {"name": "n", "value": 0.5}, "runAfter": after("V")}}, {}),
    ({"V": variables({"name": "n", "type": "float", "value": 1e308}),
      "I": {"type": "DecrementVariable", "inputs": {"name": "n", "value": 2**1100}, "runAfter": after("V")}}, {}),
    ({"V": variables({"name": "n", "type": "float", "value": 1e308}),
      "I": {"type": "IncrementVariable", "inputs": {"name": "n", "value": 1e308}, "runAfter": after("V")},
      "J": {"type": "IncrementVariable", "inputs": {"name": "n", "value": "@float('nan')"}, "runAfter": after("I")},
      "C": compose("@variables('n')", runAfter=after("J"))}, {}),
    ({"V": variables({"name": "n", "type": "integer", "value": 9007199254740993}, {"name": "f", "type": "float", "value": 0.5},
                     {"name": "b", "type": "boolean", "value": True}),
      "I": {"type": "IncrementVariable", "inputs": {"name": "n", "value": 0.0}, "runAfter": after("V")},
      "J": {"type": "DecrementVariable", "inputs": {"name": "f", "value": True}, "runAfter": after("I")},
      "K": {"type": "IncrementVariable", "inputs": {"name": "b"}, "runAfter": after("J")},
      "C": compose(["@variables('n')", "@variables('f')", "@variables('b')"], runAfter=after("K"))}, {}),
    ({"U": {"type": "Until", "expression": "@equals(iterationIndexes('U'), 2)", "limit": {"count": 60}, "actions": {
        "C": compose("@iterationIndexes('U')"), "F": {"type": "Http", "runAfter": after("C")}}},
      "After": compose("@iterationIndexes('U')", runAfter={"U": ["Failed", "Succeeded"]})},
     {"mocks": {"F": [{"status": "Failed"}, {}, {"status": "TimedOut"}]}}),
    ({"F": {"type": "Foreach", "foreach": "@createArray('a', 'b')", "actions": {
        "G": {"type": "Foreach", "foreach": "@createArray(1, 2)", "actions": {
            "C": compose("@{items('F')}@{items('G')}@{item()}"),
            "Q": {"type": "Query", "runAfter": after("C"), "inputs": {
                "from": "@createArray(5, 6)", "where": "@equals(concat(items('F'), string(items('G')), string(item())), 'b26')"}},
            "N": {"type": "Select", "inputs": {"from": "@createArray(0)", "select": "@items(null)"}, "runAfter": after("Q")}}}}},
      "R": compose(["@result('F')", "@result('G')"], runAfter=after("F"))}, {}),
    ({"S": {"type": "Switch", "expression": "@triggerBody()", "cases": {
        "a": {"case": {"count": 2.0}, "actions": {"A": compose("a")}}, "b": "junk", "c": {"actions": {"C": {"type": "Compose"}}}}}},
     {"trigger": {"count": 2}}),
    ({"S": {"type": "Switch", "expression": "@null", "cases": {"c": {"actions": {"C": compose("no case is null")}}},
            "default": {"actions": {"D": {"type": "Compose"}}}}}, {}),
    ({"I": {"type": "If", "expression": "@true", "actions": {"X": {"type": "Http"}}, "runAfter": {}},
      "H": compose("@result('I')", runAfter={"I": ["FAILED", "skipped"]}),
      "Z": compose("@actions('I')", runAfter={"H": ["Succeeded", "Skipped"]})}, {"mocks": {"X": [{"status": "TimedOut", "outputs": {"e": 1}}]}}),
    ({"A": {"type": "Http", "runAfter": {"Nope": ["Succeeded"]}}, "B": compose("x", runAfter={"A": ["failed"]}),
      "C": {"type": "Compose", "runAfter": {"A": "Failed", "B": [1, None]}}, "D": {"type": "Compose", "runAfter": ["A"]},
      "E": {"type": "Compose", "runAfter": {"A": ["Succeeded", "Failed"], "B": ["Skipped", "Succeeded"]}}}, {"mocks": {"A": [{"status": "Failed"}]}}),
    ({"Q": {"type": "Query", "inputs": {"from": "@createArray(1, 2)", "where": "@item()"}}}, {}),
    ({"Q": {"type": "Query", "inputs": {"from": "@createArray(1, 2)"}}}, {}),
    ({"Q": {"type": "Query", "inputs": "junk"}}, {}),
    ({"Q": {"type": "Select", "inputs": {"from": "@createArray(1, 2)"}}}, {}),
    ({"Q": {"type": "Select", "inputs": {"from": "@json('[[1], [2]]')", "select": {"first": "@item()[0]", "same": "@item()"}}},
      "C": compose("@first(body('Q'))?['same']", runAfter=after("Q"))}, {}),
    ({"P": {"type": "ParseJson", "inputs": {"content": "@triggerBody()"}}, "P2": {"type": "ParseJson", "inputs": {"content": "@string(triggerBody())"}},
      "P3": {"type": "ParseJson"}, "P4": {"type": "ParseJson", "inputs": {"content": " [1] "}}}, {"trigger": {"a": [1, 2.0]}}),
    ({"W": {"type": "Wait"}, "U": {"type": "Until", "expression": "@true", "limit": {"count": "2"}}}, {}),
    ({"U": {"type": "Until", "expression": "@true", "limit": {"count": 18446744073709551616}, "actions": {"C": compose("@iterationIndexes('U')")}}}, {}),
    ({"U": {"type": "Until", "expression": "@true"}}, {}), ({"U": {"type": "Until", "expression": "@true", "limit": 5}}, {}),
    ({"U": {"type": "Until", "expression": "@x(", "limit": {"count": 1}, "actions": {}}}, {}),
    ({"F": {"type": "Foreach", "foreach": "abc", "actions": {}}}, {}), ({"F": {"type": "Foreach", "actions": {}}}, {}),
    ({"F": {"type": "Foreach", "foreach": "@createArray(1)", "actions": "junk"}}, {}), ({"F": {"type": "Foreach", "foreach": "@createArray(1)"}}, {}),
    ({"I": {"type": "If", "expression": "@true"}}, {}), ({"I": {"type": "If"}}, {}), ({"I": {"type": "If", "expression": "@false", "else": "junk"}}, {}),
    ({"I": {"type": "If", "expression": {"and": 5}, "actions": {}}}, {}), ({"I": {"type": "If", "expression": {"x": 5}, "actions": {}}}, {}),
    ({"S": {"type": "Switch"}}, {}), ({"S": {"type": "Switch", "expression": "@1", "cases": "junk", "default": "junk"}}, {}),
    ({"S": {"type": "SetVariable"}}, {}), ({"S": {"type": "AppendToStringVariable", "inputs": {"name": "", "value": ""}}}, {}),
    ({"V": {"type": "InitializeVariable"}, "W": {"type": "InitializeVariable", "inputs": {"variables": {"name": "x"}}}, "C": compose("@variables('x')")}, {}),
    ({"V": variables({"name": "s", "type": "String", "value": "a"}, {"name": "x", "type": "ARRAY"}),
      "A": {"type": "AppendToStringVariable", "inputs": {"name": "s", "value": "@{1}\u00e9"}, "runAfter": after("V")},
      "B": {"type": "AppendToStringVariable", "inputs": {"name": "x", "value": "b"}, "runAfter": after("A")}}, {}),
    ({"C": compose({"now": "@utcNow()", "g": "@guid()", "g2": "@guid('N')", "w": "@workflow()", "p": "@parameters('$connections')", "t": "@triggerOutputs()"})},
     {"now": "2026-01-31T09:00:00.5+02:00", "trigger": [1], "parameters": {"$connections": {"x": {}}}}),
    ({"C": compose("@concat(TFTPL_TOKEN, 'x')"), "D": {"type": "TFTPL_TOKEN"}}, {}),
]
HANDLER = json.dumps({"triggers": {"manual": {"type": "Request"}}, "parameters": {"ticket_prefix": {"type": "String", "defaultValue": "SIR"}}, "actions": {
    "Read": {"type": "Http", "inputs": {"method": "GET", "uri": "https://api.corp.example/incidents/@{triggerBody()?['id']}"}},
    "Compose_the_ticket": {"type": "Compose", "runAfter": after("Read"), "inputs": {
        "short_description": "@{parameters('ticket_prefix')}: @{toUpper(body('Read')?['title'])}", "hosts": "@join(body('Read')?['hosts'], ', ')"}},
    "Read_failed": {"type": "Terminate", "runAfter": {"Read": ["Failed", "TimedOut"]}, "inputs": {"runStatus": "Failed"}},
    "Create": {"type": "Http", "runAfter": after("Compose_the_ticket"), "inputs": {"method": "POST", "body": "@outputs('Compose_the_ticket')"}}}})
TEMPLATED = (
    '{"triggers": {}, "actions": {"C": {"type": "Compose", "inputs": ${jsonencode(x)}}, '
    '"D": {"type": "Compose", "inputs": "a ${b} @{concat(\'${c}\', 1)}"}}}'
)
WRAPPED = json.dumps({"name": "own-name", "properties": {
    "definition": {"parameters": {"a": {"defaultValue": [1]}, "b": {"type": "Int"}, "c": "junk"},
                   "actions": {"C": compose(["@parameters('a')", "@parameters('b')"])}},
    "parameters": {"b": {"value": 2.0}, "a": {"novalue": 1}, "d": {"value": None}, "e": "junk"}}})


def corpus_cases(out: Writer, corpus: Path) -> None:
    trigger_file, read_file = corpus / "trigger.json", corpus / "mocks" / "read.json"
    trigger = json.loads(trigger_file.read_text("utf-8")) if trigger_file.exists() else {"id": 42}
    read = json.loads(read_file.read_text("utf-8")) if read_file.exists() else RICH_READ
    for path in sorted(corpus.glob("*.json")):
        if path.name in ("trigger.json", "parameters.json"):
            continue
        text = path.read_text("utf-8")
        mocks = {"Read": [read], "Call": [read], "Create": [{}]}
        names = attempt(lambda text=text: {"names": [node.name for node in action_nodes(parse_document(text).actions)]}).get("names", [])
        mocks = {name: results for name, results in mocks.items() if name in names}
        out.add(simulate_case(text, path.stem, {"trigger": trigger, "now": "2026-01-31T09:00:00Z", "mocks": mocks}))
        out.add(simulate_case(text, path.stem, {}))


def simulate_cases(out: Writer) -> None:
    out.add(simulate_case(RICH, "rich", {"trigger": RICH_TRIGGER, "now": "2026-01-31T09:00:00Z", "mocks": RICH_MOCKS}))
    out.add(simulate_case(RICH, "rich", {"trigger": RICH_TRIGGER, "mocks": RICH_MOCKS}))
    out.add(simulate_case(RICH, "rich", {"trigger": RICH_TRIGGER, "now": "2026-01-31T09:00:00Z"}))
    out.add(simulate_case(RICH, "rich", {"now": "2026-01-31T09:00:00Z", "mocks": RICH_MOCKS}))
    out.add(simulate_case(RICH, "rich", {"trigger": RICH_TRIGGER, "now": "2026-01-31T09:00:00Z", "mocks": {**RICH_MOCKS, "Send": [{}]}}))
    for mock in ({"status": "Failed", "outputs": {"statusCode": 500}}, {"status": "TimedOut"}, {"outputs": {"body": {"hosts": []}}}, {}):
        out.add(simulate_case(RICH, "rich", {"trigger": RICH_TRIGGER, "now": "2026-01-31T09:00:00Z", "mocks": {**RICH_MOCKS, "Call": [mock]}}))
    for options in (
        {}, {"trigger": {"id": 42}, "mocks": {"Read": [RICH_READ], "Create": [{}]}, "now": "2026-01-31T09:00:00Z"},
        {"trigger": {"id": 42}, "mocks": {"Read": [{"status": "failed"}]}, "parameters": {"ticket_prefix": "INC"}},
        {"mocks": {"Zed": [{}], "Abe": [{}]}},
    ):
        out.add(simulate_case(HANDLER, "handler", options))
    for text in some(JSON_TEXTS, 12):
        out.add(simulate_case(bare({"P": {"type": "ParseJson", "inputs": {"content": text}}}), "flow", {}))
    parameters = {"labels": {"type": "Array", "defaultValue": ["x", "y"]}, "none": {"type": "String"}}
    for actions, options in HAND:
        out.add(simulate_case(bare(actions, parameters=parameters), "flow", options))
    out.add(simulate_case(TEMPLATED, "templated", {}))
    out.add(simulate_case(WRAPPED, "fallback", {}))
    out.add(simulate_case(WRAPPED, "fallback", {"parameters": {"b": "given", "z": 1}}))
    for _ in range(20 * SCALE):
        text, options = random_workflow()
        out.add(simulate_case(text, "random", options))
    if OPTIONS.corpus:
        corpus_cases(out, OPTIONS.corpus)


# Action checks ----------------------------------------------------------------------------


def actions_case(actions: Any, text: str | None = None) -> dict[str, Any]:
    case: dict[str, Any] = {"kind": "actions"}
    if text is None:
        case["actions"] = actions
    else:
        case["text"] = text
        actions = parse_document(text).actions
    case["problems"] = [[p.severity, p.rule, p.message, list(p.path), p.key] for p in action_checks.problems(actions)]
    case["nodes"] = [[n.name, n.path, list(n.parents), list(n.keys), sorted(n.siblings)] for n in action_nodes(actions)]
    return case


def check_value(pool: list[Any]) -> Any:
    pick = RNG.random()
    if pick < 0.6:
        return RNG.choice(pool)
    if pick < 0.8:
        return {"k": RNG.choice(pool), "j": [RNG.choice(pool), {"deep": RNG.choice(pool)}]}
    return [RNG.choice(pool), RNG.choice(pool)]


def check_action(depth: int, names: list[str]) -> dict[str, Any]:
    kinds = ["Compose", "SetVariable", "AppendToArrayVariable", "IncrementVariable", "Query", "Select", "Http", "DecrementVariable", "AppendToStringVariable"]
    if depth < 3:
        kinds += ["If", "Switch", "Scope", "Foreach", "Foreach", "Until"]
    kind = RNG.choice(kinds)
    action: dict[str, Any] = {"type": RNG.choice([kind, kind, kind, kind.lower(), kind.upper(), 5, None, "TFTPL_TOKEN"])}
    named = [*names, "Nope", "TFTPL_TOKEN", ""]
    pool = [
        "@item()", "@{item()?['a']}", f"@items('{RNG.choice(named)}')", f"x @{{items('{RNG.choice(named)}')}} y", "@ITEM()",
        f"@Items('{RNG.choice(named)}')", f"@concat(item(), items('{RNG.choice(named)}'))", "@items(1)", "@items(null)", "@items()",
        "@items(item())", "@item((", "plain item()", "@@item()", "@items(TFTPL_TOKEN)", "@body('x')", 1, None, True, "@{items('a''b')}",
        "@items(1.5)", "@items(true)", "x @{item(",
    ]
    members = ["inputs", "description", "metadata", "expression", "foreach", "limit", "runtimeConfiguration", "operationOptions", "trackedProperties"]
    for key in RNG.sample(members, RNG.randint(0, 4)):
        action[key] = check_value(pool)
    lowered = kind.lower()
    if lowered in ("query", "select") and RNG.random() < 0.8:
        inputs = {key: check_value(pool) for key in RNG.sample(["from", "where", "select", "other"], RNG.randint(0, 4))}
        action["inputs"] = RNG.choice([inputs, inputs, inputs, "TFTPL_TOKEN", "x", None, ["from"]])
    if lowered.endswith("variable") and RNG.random() < 0.8:
        name = RNG.choice(["rows", "it's", 5, None, "", True, 1.5, "\u00e9\n", ["x"]])
        action["inputs"] = RNG.choice([{"name": name, "value": check_value(pool)}, {}, "x", {"value": 1}])
    if lowered == "until" and RNG.random() < 0.8:
        action["limit"] = RNG.choice([
            {"count": 5, "timeout": "PT1H"}, {"count": 5}, {"timeout": "x"}, {}, "TFTPL_TOKEN", 5, {"count": None, "timeout": None},
        ])
    if lowered == "foreach":
        pick = RNG.random()
        if pick < 0.3:
            action["runtimeConfiguration"] = {"concurrency": {"repetitions": RNG.choice([1, 1.0, True, 2, 20, "1", None, "TFTPL_TOKEN", 0, False])}}
        elif pick < 0.4:
            action["runtimeConfiguration"] = RNG.choice(["TFTPL_TOKEN", {"concurrency": "TFTPL_TOKEN"}, {"concurrency": 1}, {}, None, {"concurrency": {}}, 1])
        elif pick < 0.6:
            action["operationOptions"] = RNG.choice([
                "Sequential", "sequential", "SEQUENTIAL", "DisableAsyncPattern, Sequential", " sequential ,x", "Sequentially", "", 5, None,
                "x,\u00a0sequential\u2003", ["Sequential"],
            ])
    containers = {"if": ["actions", "else"], "switch": ["cases", "default"], "scope": ["actions"], "foreach": ["actions"], "until": ["actions"]}.get(lowered, [])
    if RNG.random() < 0.1:
        containers = containers + RNG.sample(["actions", "else", "default", "cases"], 1)
    for container in containers:
        if container == "actions":
            action["actions"] = RNG.choice([*[check_actions(depth + 1, names)] * 8, "junk", None])
        elif container in ("else", "default"):
            action[container] = RNG.choice([*[{"actions": check_actions(depth + 1, names)}] * 8, "junk", {}, {"actions": 5}])
        else:
            cases: dict[str, Any] = {}
            for index in range(RNG.randint(0, 3)):
                cases[f"case{index}"] = RNG.choice([*[{"case": index, "actions": check_actions(depth + 1, names)}] * 6, "junk", {}])
            action["cases"] = RNG.choice([*[cases] * 8, "junk"])
    return action


def check_actions(depth: int, names: list[str]) -> dict[str, Any]:
    actions: dict[str, Any] = {}
    for _ in range(RNG.randint(0 if depth else 1, 3 if depth else 4)):
        fresh = f"N{len(names)}"
        name = RNG.choice([fresh, fresh, fresh, RNG.choice(names) if names else "dup", "it's \u00e9"])
        names.append(name)
        action = check_action(depth, names)
        if RNG.random() < 0.6:
            run_after: Any = {RNG.choice([*names, "Nowhere"]): ["Succeeded"] for _ in range(RNG.randint(1, 3))}
            action["runAfter"] = RNG.choice([*[run_after] * 9, ["x"], "TFTPL_TOKEN", None])
        actions[name] = action
    if RNG.random() < 0.1:
        actions["junk"] = RNG.choice([1, "x", None, ["a"]])
    return actions


ORDERED = json.dumps({"triggers": {}, "actions": {
    "Read": {"type": "Http"},
    "Each": {"type": "Foreach", "foreach": "@body('Read')", "runAfter": after("Read"), "actions": {
        "Get": {"type": "Http"},
        "Keep": {"type": "Query", "runAfter": after("Get"), "inputs": {"from": "@body('Get')", "where": "@equals(item()?['a'], 1)"}},
        "Decide": {"type": "If", "expression": "@true", "runAfter": after("Keep"),
                   "actions": {"Yes": {"type": "Compose", "inputs": "@item()"}}, "else": {"actions": {"No": {"type": "Compose"}}}},
        "Route": {"type": "Switch", "expression": "@item()", "runAfter": after("Decide"), "cases": {
            "a": {"case": "a", "actions": {"CaseA": {"type": "Compose"}}}, "b": {"case": "b", "actions": {"CaseB": {"type": "Compose"}}}}}}},
    "Done": {"type": "Compose", "runAfter": after("Each")}}})
TEMPLATED_ACTIONS = (
    '{"triggers": {}, "actions": {"Keep": {"type": "Query", "inputs": ${jsonencode(x)}}, "Each": {"type": "Foreach", '
    '"foreach": "${y}", "runtimeConfiguration": ${z}, "actions": {"S": {"type": "SetVariable", '
    '"inputs": {"name": "${n}", "value": "@items(\'${l}\')"}}}}}}'
)


def action_cases(out: Writer) -> None:
    for text in (RICH, HANDLER, ORDERED, TEMPLATED_ACTIONS, TEMPLATED, WRAPPED):
        out.add(actions_case(None, text))
    for actions, _ in HAND:
        out.add(actions_case(actions))
    for _ in range(25 * SCALE):
        out.add(actions_case(check_actions(0, [])))
    if OPTIONS.corpus:
        for path in sorted(OPTIONS.corpus.glob("*.json")):
            case = attempt(lambda path=path: actions_case(None, path.read_text("utf-8")))
            if "error" not in case:
                out.add(case)


def tokensafe_cases(out: Writer) -> None:
    texts = [
        '{"a": ${x}, "b": "p-${y}-q", "c": "\\"${z}\\"", "d": "$${kept}", "e": ${ {nested} }}',
        '{"a": ${x}, "b": "p-${y.z}-q", "c": "$${kept}", "d": ${ {\n  nested\n} }, "\u00e9": "${\u00e9\u00e9}"}',
        "${", "${}", "$${", "$${x}", "${ unclosed", '"${a}"${b}"${c}', '"\\${a}" ${b}', '"\\\\${a}"', "${a}${b}", '{"k": "${a}${b}"}',
        '"a\\', "${{}}", "${}}}", '"${"}"}"', "x${\U0001f600}y", '{"a": "\\"${x}"}', "$$${x}", "$ {x}", '"${a\nb}"', "${a\r\nb}",
    ]
    marks = ['"', "\\", "${", "$${", "}", "{", "a", " ", "\n", "\u00e9", ":", "$"]
    for _ in range(60 * SCALE):
        texts.append("".join(RNG.choice(marks) for _ in range(RNG.randint(1, 14))))
    for text in texts:
        out.add({"kind": "tokensafe", "text": text, "plain": token_safe_json(text), "same": token_safe_json(text, same_length=True)})


# Documents and the whole check -----------------------------------------------------------

HERE = Path(__file__).resolve().parent
FIXTURES = ("code-view.json", "arm-resource.json", "bare.json", "secure-code-view.json", "references.json", "ordered.json", "handler.json")
SCHEMA_ADDRESS = "https://schema.management.azure.com/providers/Microsoft.Logic/schemas/2016-06-01/workflowdefinition.json#"


def findings_of(text: str, name: str | None, supplied: list[str], connections: list[str], callback: str | None, schema: bool) -> dict[str, Any]:
    document = parse_document(text, default_name=name)
    found = check(document, supplied=supplied, connections=connections, callback_trigger=callback, schema=wdl.schema() if schema else None)
    return {"findings": [[f.workflow, f.severity, f.rule, f.message, f.source, f.line, f.column] for f in found]}


def check_case(text: str, name: str | None = None, supplied: tuple[str, ...] = (), connections: tuple[str, ...] = (),
               callback: str | None = None, schema: bool = False) -> dict[str, Any]:
    asked = (text, name, list(supplied), list(connections), callback, schema)
    case: dict[str, Any] = {"kind": "check", "text": text, "name": name, "supplied": asked[2], "connections": asked[3], "callback": callback, "schema": schema}
    case["want"] = attempt(lambda: findings_of(*asked))
    if case["want"].get("error", {}).get("class") == "IndexError":
        real = checks_module._places

        def careful(given: str) -> Any:
            try:
                return real(given)
            except IndexError:
                return None

        checks_module._places = careful
        try:
            case["want"] = attempt(lambda: findings_of(*asked))
        finally:
            checks_module._places = real
        case["python_stops"] = "IndexError"
    return case


def parse_case(text: str, name: str | None = None) -> dict[str, Any]:
    def run() -> dict[str, Any]:
        document = parse_document(text, default_name=name)
        want: dict[str, Any] = {"shape": document.shape, "name": document.name, "definition": json.dumps(document.definition),
                                "values": None if document.parameter_values is None else json.dumps(document.parameter_values)}
        whole = want["definition"] + (want["values"] or "")
        if ESCAPED_SURROGATE.search(whole):
            want["surrogate"] = True
        if text.isascii() and "NaN" not in whole and "Infinity" not in whole and "\\u" not in whole and "<" not in whole and ">" not in whole and "&" not in whole:
            want["compact"] = json.dumps(document.definition, separators=(",", ":"))
        return want
    return {"kind": "parse", "text": text, "name": name, "want": attempt(run)}


def compare_case(left: str, right: str, values: bool) -> dict[str, Any]:
    def run() -> dict[str, Any]:
        found = compare(parse_document(left), parse_document(right), parameter_values=values)
        return {"differences": [[item.path, item.change, json.dumps(item.reference), json.dumps(item.difference)] for item in found]}
    return {"kind": "compare", "left": left, "right": right, "values": values, "want": attempt(run)}


def defaults_case(text: str, force: bool) -> dict[str, Any]:
    def run() -> dict[str, Any]:
        definition, added = with_parameter_defaults(parse_document(text), force=force)
        return {"text": json.dumps(definition, indent=2), "added": added}
    return {"kind": "defaults", "text": text, "force": force, "want": attempt(run)}


def tables_case(text: str, name: str | None, supplied: tuple[str, ...] = ()) -> dict[str, Any]:
    def run() -> dict[str, Any]:
        document = parse_document(text, default_name=name)
        return {
            "statuses": [[s.workflow, s.name, s.type, s.secure, s.satisfied, s.satisfied_by, s.reason, s.source]
                         for s in parameter_status(document, supplied=supplied)],
            "connections": [[c.workflow, c.key, c.connection_name, c.connection_id, c.managed_api_id, c.authentication, c.source, c.managed_identity]
                            for c in connections_of(document)],
            "references": [[r.workflow, r.key, list(r.used_by), r.wired, r.source] for r in connection_references(document)],
        }
    return {"kind": "tables", "text": text, "name": name, "supplied": list(supplied), "want": attempt(run)}


# Texts that are not JSON, one of each kind of mistake, and ones that only look wrong.
NOT_JSON = [
    "", " ", "\n\t ", "\x1c\x1d", "\u00a0", "\u2003\u3000", "{", "}", "[", "[1]", '"text"', "1", "null", "true", "{]", '{"a": 1,}', '{"a": 1,, "b": 2}', '{"a" 1}', '{"a": }',
    '{"a": 1 "b": 2}', "{'a': 1}", "{a: 1}", '{"a": 1} x', '{"a": 1}{"b": 2}', '{"a": tru}', '{"a": nul}', '{"a": 01}', '{"a": 1.}', '{"a": .5}', '{"a": +1}',
    '{"a": 1e}', '{"a": -}', '{"a": "x}', '{"a": "x\ny"}', '{"a": "x\ty"}', '{"a": "\\q"}', '{"a": "\\u12"}', '{"a": "\\u12G4"}', '{"a": "\\ud83d"}', '{"a": [1, 2}',
    '{"a": [1 2]}', '{"a": [1,]}', '{"a": {"b": 1}', '// note\n{"a": 1}', '{"a": 1} // note', '{/* why */ "a": 1}', '{"a": NaN}', '{"a": Infinity}', '{"a": -Infinity}',
    '{"a": nan}', '{"a": -NaN}', '{"a": 1e400}', '{"a": -1e400}', "\ufeff{}", '\ufeff{"actions": {}}', '{"a": 1}\n\n', '\n\n  {"a": 1}', '{"a":\n1,\n"b" 2}',
    '{"\u00e9\U0001f600": 1, "b" 2}', '{"a": "\U0001f600" "b"}', '{"definition": [1]}', '{"definition": "x", "properties": 5}', '{"properties": {"definition": 1}}',
    '{"properties": {"definition": {}}, "definition": {"actions": {}}}', '{"name": 5, "definition": {}}', '{"name": "n", "definition": {}, "parameters": []}',
    '{"properties": {"definition": {}, "parameters": 5}, "name": "arm"}', '{"definition": {}, "parameters": {}}', '{"a": 1, "a": 2, "a": {"b": 1, "b": [1, 1.0]}}',
    '{"a": ${x}}', '{"a": "${x}"}', '{"a": ${x}, "b": ${y} "c": 1}', '{"${k}": 1, "${k}": 2}', '{"a": $${x}}', '{"a": "$${x}"}', "${whole}", '{"a": ${x', '{"a": "${x"}',
    '{"a": "${join(",\n", x)}"}', '{"a": ${\n multi \n}}', '[${x}]',
]

NUMBERS = ["0", "-0", "1", "-1", "1.0", "1.50", "-0.0", "0.1", "1E2", "1e2", "1e+2", "1E-2", "100", "100.0", "1e16", "1e15", "1e22", "1e-7", "0.0001", "0.00001",
           "123456789012345678901234567890", "-123456789012345678901234567890", "1.7976931348623157e308", "1e400", "-1e400", "5e-324", "1e-400", "2.5e-8",
           "9007199254740993", "9007199254740993.0", "0.30000000000000004", "1.0000000000000002", "NaN", "Infinity", "-Infinity", "12345678901234567890.5", "3.0e0", "1.10"]


def numbers_text(picked: list[str], other: list[str] | None = None) -> str:
    """A code view export holding numbers as written: in an action, a default and a value."""
    listed = ", ".join(picked)
    return ('{"definition": {"parameters": {"n": {"type": "Array", "defaultValue": [' + ", ".join(other or picked) + ']}, "m": {"type": "Array"}, '
            '"f": {"type": "Float"}}, "triggers": {"manual": {"type": "Request"}}, '
            '"actions": {"Hold": {"type": "Compose", "inputs": {"all": [' + listed + '], "first": ' + picked[0] + '}}}}, '
            '"parameters": {"m": {"value": [' + listed + ']}, "f": {"value": ' + picked[-1] + '}}}')


def document_cases(out: Writer) -> None:
    for text in NOT_JSON:
        out.add(parse_case(text))
        out.add(parse_case(text, "named"))
    for name in FIXTURES:
        text = (HERE / name).read_text("utf-8")
        out.add(parse_case(text, name.removesuffix(".json")))
        out.add(tables_case(text, name.removesuffix(".json")))
        out.add(tables_case(text, None, ("ticket_prefix", "nope")))
        for force in (False, True):
            out.add(defaults_case(text, force))
        for other in FIXTURES if MORE else FIXTURES[:2]:
            out.add(compare_case(text, (HERE / other).read_text("utf-8"), name < other))
    # Numbers, each on its own and in runs, read, written back, compared and copied down.
    for number in NUMBERS:
        out.add(parse_case(numbers_text([number])))
    for _ in range(12 * SCALE):
        picked = RNG.sample(NUMBERS, RNG.randint(2, 8))
        other = [RNG.choice(NUMBERS) if RNG.random() < 0.5 else number for number in picked]
        text, changed = numbers_text(picked), numbers_text(other)
        out.add(parse_case(text))
        out.add(compare_case(text, changed, True))
        out.add(compare_case(changed, text, False))
        out.add(defaults_case(text, RNG.random() < 0.5))
    # Text cut short or spoiled at one place, which is each mistake a hand makes.
    sources = [(HERE / "code-view.json").read_text("utf-8"), json.dumps(json.loads((HERE / "ordered.json").read_text("utf-8"))),
               '{"definition": {"actions": {"R\u00e9sum\u00e9": {"type": "Compose", "inputs": "\U0001f600 ${x}"}}}, "parameters": {"a": {"value": [1, 2.5, null, true]}}}']
    for _ in range(70 * SCALE):
        source = RNG.choice(sources)
        at = RNG.randrange(len(source))
        how = RNG.randrange(5)
        if how == 0:
            spoiled = source[:at]
        elif how == 1:
            spoiled = source[:at] + source[at + 1:]
        elif how == 2:
            spoiled = source[:at] + RNG.choice(',:{}[]"\\\n\tx0-.eE') + source[at:]
        elif how == 3:
            spoiled = source[:at] + RNG.choice(',:{}[]"\\\n\tx0') + source[at + 1:]
        else:
            other_at = RNG.randrange(len(source))
            spoiled = source[:min(at, other_at)] + source[max(at, other_at):]
        out.add(parse_case(spoiled, "spoiled"))
    if OPTIONS.corpus:
        for path in sorted([*OPTIONS.corpus.glob("*.json"), *OPTIONS.corpus.glob("*.json.tftpl")]):
            text = path.read_text("utf-8-sig")
            name = path.name.removesuffix(".tftpl").removesuffix(".json")
            out.add(parse_case(text, name))
            out.add(tables_case(text, name))
            out.add(defaults_case(text, True))
            out.add(compare_case(text, (HERE / "code-view.json").read_text("utf-8"), True))


# Actions and triggers of every form, right and nearly right, to build definitions from.
def action_forms() -> list[dict[str, Any]]:
    return [
        {"type": "Http", "inputs": {"method": "GET", "uri": "https://api.example.com/x", "headers": {"a": "b"}, "retryPolicy": {"type": "fixed", "count": 2, "interval": "PT5S"}}},
        {"type": "Http", "inputs": {"method": "POST", "uri": "@parameters('uri')", "body": {"n": 1.5}, "authentication": {"type": "ManagedServiceIdentity", "audience": "https://graph.microsoft.com"}}},
        {"type": "Http", "inputs": {"method": "GET", "uri": "https://x", "authentication": {"type": "Basic", "username": "u", "password": "@parameters('p')"}},
         "runtimeConfiguration": {"contentTransfer": {"transferMode": "Chunked"}, "paginationPolicy": {"minimumItemCount": 10}}},
        {"type": "Compose", "inputs": "@concat('a', triggerBody()?['b'])"},
        {"type": "Compose", "inputs": {"x": ["@body('Read')", 1, None, True], "y": "plain"}, "description": "a note", "metadata": {"k": "v"}},
        {"type": "InitializeVariable", "inputs": {"variables": [{"name": "rows", "type": "Array", "value": []}]}},
        {"type": "InitializeVariable", "inputs": {"variables": [{"name": "count", "type": "integer", "value": 0}]}},
        {"type": "SetVariable", "inputs": {"name": "count", "value": "@add(variables('count'), 1)"}},
        {"type": "AppendToArrayVariable", "inputs": {"name": "rows", "value": "@item()"}},
        {"type": "IncrementVariable", "inputs": {"name": "count", "value": 1}},
        {"type": "Query", "inputs": {"from": "@body('Read')", "where": "@greater(item()?['n'], 1)"}},
        {"type": "Select", "inputs": {"from": "@body('Read')", "select": {"n": "@item()?['n']"}}},
        {"type": "Join", "inputs": {"from": "@variables('rows')", "joinWith": ", "}},
        {"type": "ParseJson", "inputs": {"content": "@body('Read')", "schema": {"type": "object"}}},
        {"type": "Table", "inputs": {"from": "@body('Read')", "format": "CSV", "columns": [{"header": "N", "value": "@item()?['n']"}]}},
        {"type": "Response", "kind": "Http", "inputs": {"statusCode": 200, "headers": {"Content-Type": "application/json"}, "body": "@body('Read')"}},
        {"type": "Terminate", "inputs": {"runStatus": "Failed", "runError": {"code": "E1", "message": "stopped"}}},
        {"type": "Wait", "inputs": {"interval": {"count": 5, "unit": "Minute"}}},
        {"type": "Wait", "inputs": {"until": {"timestamp": "2026-01-31T09:00:00Z"}}},
        {"type": "Workflow", "inputs": {"host": {"workflow": {"id": "/subscriptions/x/resourceGroups/y/providers/Microsoft.Logic/workflows/handler"}, "triggerName": "manual"}, "body": {}}},
        {"type": "ApiConnection", "inputs": {"host": {"connection": {"name": "@parameters('$connections')['office365']['connectionId']"}}, "method": "post", "path": "/v2/Mail"}},
        {"type": "ApiConnectionWebhook", "inputs": {"host": {"connection": {"name": "@parameters('$connections')['teams']['connectionId']"}}, "path": "/hook", "body": {}}},
        {"type": "Function", "inputs": {"function": {"id": "/subscriptions/x/resourceGroups/y/providers/Microsoft.Web/sites/app/functions/run"}, "method": "POST", "queries": {"a": "b"}}},
        {"type": "JavaScriptCode", "inputs": {"code": "return 1;"}},
        {"type": "Expression", "kind": "AddToTime", "inputs": {"baseTime": "@utcNow()", "interval": 1, "timeUnit": "Hour"}},
        {"type": "Expression", "kind": "ConvertTimeZone", "inputs": {"baseTime": "@utcNow()", "sourceTimeZone": "UTC", "destinationTimeZone": "GMT Standard Time"}},
        {"type": "ApiManagement", "inputs": {"api": {"id": "/subscriptions/x/apis/a"}, "pathTemplate": {"template": "/a/{b}", "parameters": {"b": "1"}}, "method": "get"}},
        {"type": "Xslt", "inputs": {"content": "@body('Read')", "integrationAccount": {"map": {"name": "m"}}}},
        {"type": "Liquid", "kind": "JsonToJson", "inputs": {"content": "@body('Read')", "integrationAccount": {"map": {"name": "m"}}}},
        {"type": "htpp", "inputs": {}},
        {"type": "compose"},
        {"inputs": "typeless"},
    ]


def trigger_forms() -> list[dict[str, Any]]:
    return [
        {"type": "Request", "kind": "Http", "inputs": {"schema": {"type": "object"}, "method": "POST"}},
        {"type": "Recurrence", "recurrence": {"frequency": "Day", "interval": 1, "schedule": {"hours": [9], "minutes": [0]}, "timeZone": "GMT Standard Time"}},
        {"type": "Http", "inputs": {"method": "GET", "uri": "https://api.example.com/poll"}, "recurrence": {"frequency": "Minute", "interval": 5}},
        {"type": "ApiConnection", "inputs": {"host": {"connection": {"name": "@parameters('$connections')['azuresentinel']['connectionId']"}}, "method": "get", "path": "/x"},
         "recurrence": {"frequency": "Minute", "interval": 3}, "splitOn": "@triggerBody()?['value']"},
        {"type": "ApiConnectionWebhook", "inputs": {"host": {"connection": {"name": "@parameters('$connections')['teams']['connectionId']"}}, "path": "/subscribe", "body": {}}},
        {"type": "HttpWebhook", "inputs": {"subscribe": {"method": "POST", "uri": "https://x/s"}, "unsubscribe": {"method": "POST", "uri": "https://x/u"}}},
        {"type": "Batch", "inputs": {"mode": "Inline", "configurations": {"b": {"releaseCriteria": {"messageCount": 10}}}}},
        {"type": "SlidingWindow", "recurrence": {"frequency": "Hour", "interval": 1}},
        {"type": "manual"},
    ]


WRONG_EXPRESSIONS = ["@concat('a', )", "@concatt('a')", "@x(", "Hi @{frobnicate()}", "@decodeBase64('a')", "@{parameters('u'}", "@sbustring('a', 1)", "@first(1)]", "@",
                     "@{}", "@@fine", "@{concat('a')} and @{nope(}", "@body('Read')?['x'", "@parse('{}')", "@equals(1, 'a'", "@item()", "@items('Nowhere')",
                     "@toLower(body('R\u00e9sum\u00e9'))", "@unknown\U0001f600()", "@not valid", "plain text", "@add(1, 2)", "@{utcNow()}"]
ODD_NAMES = ["R\u00e9sum\u00e9", "\U0001f600_Step", "a.b", 'q"uote', "sp ace", "\u4e2d\u6587", "x[0]", "", "Read", "TFTPL_TOKEN_like"]


def some_actions(depth: int, taken: list[str]) -> dict[str, Any]:
    """Actions of every form, in containers to ``depth``, each named once and most run
    after the one before, as a designer writes them."""
    actions: dict[str, Any] = {}
    before: str | None = None
    for _ in range(RNG.randint(1, 3 if depth else 4)):
        name = RNG.choice(ODD_NAMES) if RNG.random() < 0.08 else f"Step_{len(taken)}"
        if name in taken:
            name = f"{name}_{len(taken)}"
        taken.append(name)
        pick = RNG.random()
        if depth < 3 and pick < 0.3:
            inner = some_actions(depth + 1, taken)
            action = RNG.choice([
                lambda: {"type": "Foreach", "foreach": "@body('Read')", "actions": inner, "runtimeConfiguration": {"concurrency": {"repetitions": RNG.choice([1, 20])}}},
                lambda: {"type": "Foreach", "foreach": "@triggerBody()?['rows']", "actions": inner},
                lambda: {"type": "If", "expression": {"and": [{"equals": ["@triggerBody()?['a']", 1]}]}, "actions": inner, "else": {"actions": some_actions(depth + 1, taken)}},
                lambda: {"type": "Switch", "expression": "@triggerBody()?['kind']", "cases": {"one": {"case": "a", "actions": inner}, "two": {"case": 2, "actions": {}}},
                         "default": {"actions": some_actions(depth + 1, taken)}},
                lambda: {"type": "Until", "expression": "@equals(variables('count'), 3)", "limit": {"count": 5, "timeout": "PT1H"}, "actions": inner},
                lambda: {"type": "Scope", "actions": inner},
            ])()
        else:
            action = copy(RNG.choice(action_forms()))
        if before is not None and RNG.random() < 0.8:
            action["runAfter"] = {before: RNG.choice([["Succeeded"], ["Succeeded", "Failed"], ["Skipped", "TimedOut"], []])}
        elif RNG.random() < 0.3:
            action["runAfter"] = {}
        actions[name] = action
        before = name
    return actions


def paths_in(value: Any, path: tuple[Any, ...] = ()) -> list[tuple[Any, ...]]:
    found = [path] if path else []
    if isinstance(value, dict):
        for key, item in value.items():
            found += paths_in(item, (*path, key))
    elif isinstance(value, list):
        for index, item in enumerate(value):
            found += paths_in(item, (*path, index))
    return found


def parent_of(root: Any, path: tuple[Any, ...]) -> Any:
    for step in path[:-1]:
        root = root[step]
    return root


def spoil(definition: dict[str, Any]) -> None:
    """One thing wrong, somewhere: a value of another type, a key gone, misspelt or
    unknown, a list too short or too long, an expression Azure would refuse, a type no
    action has, a runAfter naming nothing beside it, an action without what it needs, a
    loop's item where no loop is."""
    paths = paths_in(definition)
    if not paths:
        return

    def among(test: Any) -> tuple[Any, Any, Any] | None:
        """A place chosen from those whose (parent, key, value) pass ``test``."""
        fits = []
        for path in paths:
            parent = parent_of(definition, path)
            if test(parent, path[-1], parent[path[-1]]):
                fits.append((parent, path[-1], parent[path[-1]]))
        return RNG.choice(fits) if fits else None

    def is_step(_parent: Any, _key: Any, value: Any) -> bool:
        return isinstance(value, dict) and "type" in value and not isinstance(value.get("type"), dict)

    how = RNG.randrange(16)
    if how == 0 and (found := among(lambda *_: True)):
        parent, last, _ = found
        parent[last] = RNG.choice([None, True, 0, 1.5, -3, "", "text", [], {}, [1], {"k": "v"}, "@parameters('x')", "@{bad(", 10**20, "TFTPL_TOKEN"])
    elif how == 1 and (found := among(lambda parent, *_: isinstance(parent, dict))):
        del found[0][found[1]]
    elif how == 2 and (found := among(lambda parent, *_: isinstance(parent, dict))):
        parent, last, _ = found
        parent[RNG.choice([str(last).lower(), str(last).upper(), str(last)[:-1], str(last) + "s", "extra", "descripton", "$" + str(last)])] = parent.pop(last)
    elif how == 3 and (found := among(lambda _p, _k, value: isinstance(value, dict))):
        found[2][RNG.choice(["unknown", "x-note", "Type", "runafter", "\u00e9", "metadata", "description", "kind", "trackedProperties", "limit"])] = RNG.choice(
            [1, "v", {}, [], None, "@bad(", {"type": "Compose"}])
    elif how == 4 and (found := among(lambda _p, _k, value: isinstance(value, str) and value)):
        parent, last, value = found
        parent[last] = RNG.choice([value.lower(), value.upper(), value[:-1], value + "x", value.swapcase(), " " + value, value[1:]])
    elif how == 5 and (found := among(lambda _p, _k, value: isinstance(value, list))):
        parent, last, value = found
        parent[last] = RNG.choice([[], value + value, value + [value[0] if value else 1], value[:1], [*value, None]])
    elif how == 6 and (found := among(lambda _p, _k, value: isinstance(value, dict))):
        parent, last, value = found
        parent[last] = RNG.choice([{}, {**value, **{str(k) + "2": v for k, v in value.items()}}])
    elif how == 7 and (found := among(lambda *_: True)):
        found[0][found[1]] = RNG.choice(WRONG_EXPRESSIONS)
    elif how == 8 and (found := among(is_step)):
        _, last, value = found
        elsewhere = among(is_step)
        value["runAfter"] = RNG.choice([{str(last): ["Succeeded"]}, {"Nowhere": ["Succeeded"]}, {str(elsewhere[1]) if elsewhere else "x": ["Failed"]}, {"Step_1": ["Bogus"]},
                                        {"Step_2": "Succeeded"}, ["Step_0"], "Step_0", {"Step_0": []}, {str(last): ["Succeeded"], "Nowhere": ["Skipped"]}])
    elif how == 9 and (found := among(lambda _p, _k, value: isinstance(value, dict))):
        found[2][RNG.choice(["inputs", "note", "value", "body"])] = RNG.choice(WRONG_EXPRESSIONS + [{"deep": [RNG.choice(WRONG_EXPRESSIONS), {"er": RNG.choice(WRONG_EXPRESSIONS)}]}])
    elif how == 10 and (found := among(lambda _p, _k, value: isinstance(value, (int, float)) and not isinstance(value, bool))):
        found[0][found[1]] = RNG.choice([-1, 0, 1.5, 10**12, "5", "@parameters('n')", True])
    elif how == 11 and (found := among(is_step)):
        kind = str(found[2]["type"])
        found[2]["type"] = RNG.choice([kind.lower(), kind.upper(), kind[:-1], kind + "s", "Htpp", "Foreach", "If", "Query", "Compose", "Wait", "", 5, None, "InitializeVariable"])
    elif how == 12 and (found := among(is_step)):
        step = found[2]
        inside = step["inputs"] if isinstance(step.get("inputs"), dict) and step["inputs"] and RNG.random() < 0.6 else step
        del inside[RNG.choice(list(inside))]
    elif how == 13 and (found := among(is_step)):
        step = found[2]
        pick = RNG.randrange(4)
        if pick == 0:
            step["inputs"] = RNG.choice(["@item()", {"x": ["@items('Nowhere')"]}, "@{item()?['n']}", "@items('" + str(found[1]) + "')"])
        elif pick == 1 and isinstance(step.get("actions"), dict):
            step["actions"]["Write_" + str(len(step["actions"]))] = RNG.choice([
                {"type": "SetVariable", "inputs": {"name": "count", "value": 1}}, {"type": "AppendToArrayVariable", "inputs": {"name": "rows", "value": "@item()"}},
                {"type": "IncrementVariable", "inputs": {"name": "count"}}, {"type": "AppendToStringVariable", "inputs": {"name": "s", "value": "x"}}])
        elif pick == 2:
            step["runtimeConfiguration"] = RNG.choice([{"concurrency": {"repetitions": 1}}, {"concurrency": {"repetitions": 50}}, {"concurrency": {}}, {}, {"concurrency": {"repetitions": "1"}}])
        else:
            step["type"] = "Foreach"
    elif how == 14 and (found := among(is_step)):
        step = found[2]
        step.update(RNG.choice([
            {"type": "If", "expression": RNG.choice([5, [], None, {"and": 5}, {"nor": []}, "@x("]), "actions": {}},
            {"type": "Wait", "inputs": {"interval": {"count": 1, "unit": "Minute"}, "until": {"timestamp": "2026-01-31T09:00:00Z"}}},
            {"type": "InitializeVariable", "inputs": {"variables": RNG.choice([[], [{"name": "a", "type": "Array"}, {"name": "b", "type": "Bogus"}], [{}], "x"])}},
            {"type": "Response", "inputs": {"statusCode": RNG.choice([200, "200", "@x(", None]), "headers": RNG.choice([5, "h", {"a": 1}, ["x"]])}},
            {"type": "Function", "inputs": {"function": {"id": "/f"}, "queries": {"a": RNG.choice([1, None, [], {}])}}},
            {"type": "HttpWebhook", "inputs": {"subscribe": RNG.choice([5, {}, "x"]), "unsubscribe": RNG.choice([[], {"method": 5}])}},
            {"type": "Http", "inputs": {"method": "GET", "uri": "https://x", "authentication": RNG.choice([{"type": "Bogus"}, {"type": "Basic"}, 5, {"type": "ClientCertificate", "pfx": 1}, {}])}},
            {"type": "Switch", "expression": "@x", "cases": RNG.choice([[], {"a": 5}, {"a": {"actions": []}}, {"a": {"case": {}, "actions": {}}}])},
            {"type": "Until", "expression": "@x", "limit": RNG.choice([5, {"count": "x"}, {}]), "actions": RNG.choice([[], {}, "x"])},
        ]))
    else:
        found = among(lambda *_: True)
        if found:
            found[0][found[1]] = copy(found[2])


def some_definition() -> dict[str, Any]:
    definition: dict[str, Any] = {"$schema": SCHEMA_ADDRESS, "contentVersion": RNG.choice(["1.0.0.0", "1.0.0.0", "1.0", "v1", 1])}
    if RNG.random() < 0.3:
        definition["metadata"] = {"owner": RNG.choice(["Zo\u00eb \U0001f600 \u4e2d", "team", "@not an expression here("])}
    if RNG.random() < 0.7:
        definition["parameters"] = {
            "$connections": {"type": "Object", "defaultValue": {}}, "uri": {"type": "String", "defaultValue": "https://x"},
            RNG.choice(["p", "n", "s\u00e9cret", "it's", 'q"uote', "back\\slash", "tab\there", "\U0001f600"]): RNG.choice([
                {"type": "SecureString"}, {"type": "Int"}, {"type": "Float", "defaultValue": 1.50}, {"type": "string"}, {"type": 5}, {}, "odd", {"type": ""}, {"type": None},
                {"type": ["x"]}, {"type": "S\u00e9cure"}]),
        }
    triggers = {name: copy(RNG.choice(trigger_forms())) for name in RNG.sample(["manual", "Poll", "When_\u00e9"], RNG.randint(0, 2))}
    if triggers or RNG.random() < 0.8:
        definition["triggers"] = triggers
    if RNG.random() < 0.95:
        definition["actions"] = some_actions(0, [])
    if RNG.random() < 0.4:
        definition["outputs"] = {"result": {"type": "String", "value": RNG.choice(["@body('Read')", "@sbustring('a', 1)", "fine", "@{x("])}}
    return definition


def wrapped(definition: dict[str, Any]) -> tuple[Any, str | None]:
    """The definition in one of the shapes a file has, and the name to read it under."""
    pick = RNG.random()
    values = {"p": {"value": RNG.choice(["v", 1, 1.0, None])}, "$connections": {"value": {"office365": {"connectionId": "/c/office365", "connectionName": "office365"}}}}
    if pick < 0.4:
        return definition, RNG.choice([None, "bare"])
    if pick < 0.75:
        return {"definition": definition, "parameters": RNG.choice([values, {}, values])}, RNG.choice([None, "router"])
    resource: dict[str, Any] = {"id": "/subscriptions/x/workflows/arm", "name": RNG.choice(["logic-arm", "logic-\u00e9"]), "properties": {"definition": definition, "parameters": values}}
    return resource, None


def spelt(document: Any) -> str:
    """The document as a file might hold it: any indentation, characters past ASCII as
    themselves or escaped, and Windows line ends now and then."""
    indent = RNG.choice([None, None, 1, 2, 2, 4, "\t"])
    text = json.dumps(document, indent=indent, ensure_ascii=RNG.random() < 0.3)
    if indent and RNG.random() < 0.15:
        text = text.replace("\n", "\r\n")
    return text


STRING = re.compile(r'"((?:[^"\\\n]|\\.)*)"')
TOKENS = ["${name}", "${var.x}", "${jsonencode(list)}", "${a}${b}", "$${kept}", "${ {nested} }", "${join(\",\n\", x)}", "${\n  spread\n}", "${\u00e9}"]


def templated(text: str) -> str:
    """The text as a Terraform template: tokens in place of some text, whole values and
    keys, some across lines, and now and then a key written twice."""
    for _ in range(RNG.randint(1, 3)):
        strings = list(STRING.finditer(text))
        if not strings:
            return text
        found = RNG.choice(strings)
        token = RNG.choice(TOKENS)
        how = RNG.randrange(4)
        if how == 0:  # the whole text of a string, or of a key
            text = text[:found.start(1)] + token + text[found.end(1):]
        elif how == 1:  # part of one
            at = found.start(1) + RNG.randint(0, len(found.group(1)))
            if text[at - 1] != "\\":
                text = text[:at] + token + text[at:]
        elif how == 2 and text[found.end():found.end() + 1] != ":":  # a value standing alone
            text = text[:found.start()] + RNG.choice(["${count}", "${jsonencode(x)}", "${\n  y\n}"]) + text[found.end():]
        else:  # a key given twice
            key = re.search(r'"((?:[^"\\\n]|\\.)*)":\s*', text[found.start():])
            if key:
                at = found.start() + key.start()
                text = text[:at] + key.group(0) + RNG.choice(['"first"', "1", "{}", '{"type": "Htpp"}', "[1.50]", '"@x("']) + "," + text[at:]
    return text


HAND_CHECKS = [
    '{"$schema": "' + SCHEMA_ADDRESS + '", "contentVersion": "1.0.0.0", "actions": {"Fetch": {"type": "Http", "inputs": {"method": "GET", "uri": "${uri}", '
    '"retryPolicy": {"type": "${retry_type}"}}}, "${name}": {"type": "Htpp"}, "Other": {"type": "Htpp"}}}',
    '{"actions": {"Call": {"type": "Htpp", "inputs": "${join(",\n", x)}"}}}',
    '{"actions": {"Call": {"type": "Htpp", "inputs": "${a(\n)}", "next": {"k": 1}}}}',
    '{"actions": {"Call": {"type": "Htpp", "inputs": "${a(\n)}"}, "Next": {"type": "Htpp", "x": ["@bad("]}}}',
    '{"actions": {"Call": {"type": "Compose", "inputs": "@equals(${count}, 1)"}, "Join": {"type": "Compose", "inputs": "@{concat(${a} ${b})}"}, '
    '"${name}": {"type": "Compose", "inputs": "@concatt(1)"}}}',
    '{"actions": {"Odd": 1, "When": {"type": "If", "else": 5, "actions": {"A": "@x("}}}}',
    '{"actions": {"A": {"type": "Compose", "inputs": "@x("}, "B": {"type": "Compose"}, "A": {"type": "Query", "inputs": {"from": "@item()"}, "inputs": {"where": "@y("}}}}',
    '{"definition": {"actions": {"A": {"type": "Htpp"}}, "actions": {"B": {"type": "Htpp", "runAfter": {"B": ["Succeeded"]}}}}, "definition": {"actions": {"C": {"type": "Htpp"}}}}',
    '{"\u00e9\U0001f600": "\u4e2d", "actions": {"R\u00e9sum\u00e9": {"type": "Htpp", "inputs": "@x("}, "\U0001f600": {"type": "Until"}}}',
    '{\r\n  "actions": {\r\n    "A": {"type": "Htpp",\r\n "inputs": "@x("}\r\n  }\r\n}',
    '\ufeff{"actions": {"A": {"type": "Htpp"}}}',
    '{"actions": {"A": {"type": "Compose", "inputs": NaN, "x": [Infinity, -Infinity, 1e400]}}, "contentVersion": NaN}',
    '{"actions": {"A": {"type": "Wait", "inputs": {"interval": {"count": 1.0, "unit": "Minute"}, "until": {"timestamp": "x"}}}}}',
    '{"actions": {"V": {"type": "InitializeVariable", "inputs": {"variables": []}}, "W": {"type": "InitializeVariable", "inputs": {"variables": [{"name": "a", "type": "Bogus"}, {"name": "b", "type": "Array"}]}}}}',
    '{"actions": {"T": {"type": "Table", "inputs": {"from": [], "format": "PDF"}}, "R": {"type": "Response", "inputs": {"statusCode": "200", "headers": 5}}}}',
    '{"triggers": {"t": {"type": "Recurrence", "recurrence": {"frequency": "Fortnight", "interval": "x"}}, "u": {"type": "Requestt"}}, "actions": [], "outputs": 5, "parameters": []}',
    '{"triggers": "x", "actions": "y", "outputs": {"o": {"value": ["@x(", {"deep": "@y("}]}}}',
    '{"actions": {"S": {"type": "Switch", "expression": "@x(", "cases": ["@a("], "default": {"actions": "@b(", "note": "@c("}}, "I": {"type": "If", "expression": "@d(", "actions": ["@e("], "else": {"actions": {"E": {"inputs": "@f("}}, "x": {"y": "@g("}}}}}',
    '{"actions": {"F": {"type": "Foreach", "foreach": "@x(", "actions": {"In": {"type": "AppendToArrayVariable", "inputs": {"name": "v", "value": "@item()"}}}}, "Out": {"type": "Compose", "inputs": "@item()", "runAfter": {"In": ["Succeeded"]}}}}',
    '{"properties": {"definition": {"actions": {"A": {"type": "Htpp", "inputs": "@x("}}, "contentVersion": "bad"}}, "name": "arm-one"}',
    "{}", '{"definition": {}}', '{"properties": {"definition": {}}}', '{"actions": {}}', '{"actions": {"": {"type": "Compose", "inputs": "@x("}}}',
    '{"actions": {"a.b": {"type": "Compose", "inputs": {"c d": ["@x("], "e\\"f": "@y(", "TFTPL_TOKEN": "@z("}}}}',
]


def check_cases(out: Writer) -> None:
    for text in HAND_CHECKS:
        for schema in (False, True):
            out.add(check_case(text, None, (), (), None, schema))
    for name in FIXTURES:
        text = (HERE / name).read_text("utf-8")
        for schema in (False, True):
            out.add(check_case(text, name.removesuffix(".json"), (), (), None, schema))
        out.add(check_case(json.dumps(json.loads(text)), None, ("ticket_prefix", "nope"), ("servicenow",), "manual", True))
        out.add(check_case(text, None, (), ("servicenow", "azuresentinel"), "When", False))
    for _ in range(120 * SCALE):
        definition = some_definition()
        for _ in range(RNG.choice([0, 1, 2, 2, 3, 4, 6, 9])):
            spoil(definition)
        document, name = wrapped(definition)
        text = spelt(document)
        if RNG.random() < 0.3:
            text = templated(text)
        options = ((), (), None) if RNG.random() < 0.8 else (
            RNG.choice([("p",), ("nope", "uri"), ("it's", 'q"uote', "n\u00e9\U0001f600", "new\nline")]), RNG.choice([(), ("office365",)]),
            RNG.choice([None, "manual", "Missing", "it's", 'both \' and "', "\u00e9\x7f"]))
        out.add(check_case(text, name, *options, RNG.random() < 0.8))
    if OPTIONS.corpus:
        for path in sorted([*OPTIONS.corpus.glob("*.json"), *OPTIONS.corpus.glob("*.json.tftpl")]):
            text = path.read_text("utf-8-sig")
            name = path.name.removesuffix(".tftpl").removesuffix(".json")
            for schema in (False, True):
                out.add(check_case(text, name, (), (), None, schema))
            out.add(check_case(text, name, ("nope",), ("office365",), "manual", True))


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    for name, build in (
        ("expressions", expression_cases), ("calls", call_cases), ("values", value_cases), ("timestamps", timestamp_cases),
        ("simulate", simulate_cases), ("actions", action_cases), ("tokensafe", tokensafe_cases),
        ("documents", document_cases), ("checks", check_cases),
    ):
        out = Writer(name)
        build(out)
        out.close()


main()
