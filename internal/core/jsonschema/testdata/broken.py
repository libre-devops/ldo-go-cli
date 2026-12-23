"""Writes broken.json.gz.b64: valid rules broken at random, and whether each is still
valid as the jsonschema package says.

    <ldo-cli>/.venv/bin/python testdata/broken.py > testdata/broken.json.gz.b64

The Python ldo's own tests hold core.json_schema to jsonschema for thousands of documents
made by breaking a valid one. jsonschema cannot run here, so this writes the very
documents those tests make (the same seed, so the same ones), each with jsonschema's
answer, and broken_test.go holds this package to it.

The file is a list of the three tests' sets, each {"name", "schema" (as JSON text),
"documents"}: every document is its JSON text, whether jsonschema's Draft7Validator finds
it valid, and each problem the Python ldo finds in it, as [path, key, severity, rule,
message]. It is gzipped, being six and a half thousand documents much alike, and then written in
base64, so that the file is text: the repository's tests read every file as text.
"""

import base64
import copy
import gzip
import io
import json
import random
import sys
from importlib.resources import files
from pathlib import Path

import jsonschema

import libre_devops_helpers
from libre_devops_helpers.core import json_schema, yaml_reader

sys.path.insert(0, str(Path(libre_devops_helpers.__file__).parents[2] / "tests"))

from fakes.detections import SCHEMA as MODULE_SCHEMA  # noqa: E402
from fakes.detections import rule  # noqa: E402
from fakes.shared_cases import FOLDER  # noqa: E402
from libre_devops_helpers.microsoft.detections import export_rule  # noqa: E402

SHARED = json.loads((FOLDER / "json-schema.json").read_text("utf-8"))
AGENTS = files("libre_devops_helpers.microsoft.copilot").joinpath("schemas")
AGENT = {
    "version": "v1.9",
    "name": "Hunt author",
    "description": "Writes hunting queries.",
    "instructions": "Write KQL for Defender XDR.",
    "conversation_starters": [{"title": "Start", "text": "Write a hunt"}],
    "capabilities": [{"name": "WebSearch", "sites": [{"url": "https://learn.microsoft.com"}]}],
}
CHECKED = [case for case in SHARED["cases"] if "notes" in case]

# As tests/core/test_json_schema.py breaks a document -------------------------------------

JUNK = [None, True, 0, 1.5, -3, "", "x", "PT1H", "high", "T1234", "T12", [], {}, ["a"], {"a": 1}]


def _paths(value, path=()):
    yield path
    if isinstance(value, dict):
        for key, item in value.items():
            yield from _paths(item, (*path, key))
    elif isinstance(value, list):
        for number, item in enumerate(value):
            yield from _paths(item, (*path, number))


def _break(document, rng):
    """``document`` with one to three of its values changed, dropped, added to or misnamed."""
    document = copy.deepcopy(document)
    for _ in range(rng.randint(1, 3)):
        path = rng.choice([path for path in _paths(document) if path])
        parent = document
        for step in path[:-1]:
            parent = parent[step]
        junk, roll = copy.deepcopy(rng.choice(JUNK)), rng.random()
        if roll < 0.2 and isinstance(parent, dict):
            del parent[path[-1]]
        elif roll < 0.4 and isinstance(parent, dict):
            parent[rng.choice(["extra", f"{path[-1]}s", str(path[-1]).upper()])] = junk
        elif roll < 0.5 and isinstance(parent, list):
            parent.append(junk)
        else:
            parent[path[-1]] = junk
    return document


def broken(name, schema_document, valid, count):
    ours = json_schema.Schema(schema_document, "test.schema.json")
    theirs = jsonschema.Draft7Validator(schema_document)
    rng, documents = random.Random(11), []
    for _ in range(count):
        document = _break(valid, rng)
        problems = [
            [list(problem.path), problem.key, problem.severity, problem.rule, problem.message]
            for problem in ours.check(document)
        ]
        passes = not any(problem[2] == "error" for problem in problems)
        valid_to_them = theirs.is_valid(document)
        if passes != valid_to_them:
            raise SystemExit(f"the Python ldo and jsonschema differ on {document}")
        documents.append([json.dumps(document, ensure_ascii=False), valid_to_them, problems])
    return {"name": name, "schema": json.dumps(schema_document, ensure_ascii=False), "documents": documents}


def main():
    rule_document = yaml_reader.parse(CHECKED[0]["yaml"]).documents[0]
    module_document = yaml_reader.parse(export_rule(rule(), exporter="test").text).documents[0]
    jsonschema.validate(module_document, MODULE_SCHEMA)
    agent_schema = json.loads(AGENTS.joinpath("declarative-agent-1.9.json").read_text("utf-8-sig"))
    jsonschema.validate(AGENT, agent_schema, cls=jsonschema.Draft7Validator)
    found = [
        broken("rules", SHARED["schemas"]["rule"], rule_document, 3000),
        broken("module rules", MODULE_SCHEMA, module_document, 2000),
        broken("declarative agents", agent_schema, AGENT, 1500),
    ]
    text = json.dumps(found, ensure_ascii=False, separators=(",", ":")) + "\n"
    held = io.BytesIO()
    with gzip.GzipFile(fileobj=held, mode="wb", mtime=0, compresslevel=9) as packed:
        packed.write(text.encode("utf-8"))
    sys.stdout.write(base64.encodebytes(held.getvalue()).decode("ascii"))


main()
