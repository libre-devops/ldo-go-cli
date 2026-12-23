"""Writes findings.json.gz.b64: agents to check, broken in small ways, each with what the
Python ldo's copilot validate finds in it. Run it with the Python ldo's own interpreter, its
tests folder on the path for the agents to start from (fakes/copilot.py):

    PYTHONPATH=../ldo-cli/tests ../ldo-cli/.venv/bin/python findings.py [OUT] [SEED] [HOW MANY]

A case the Python fails on with a traceback is left out, and said. So is a plugin that names
a file by an address that cannot be read (https://[bad), and an app manifest that names a
language's or a connector's so: the Go fails those, and the Python passes over them.
"""

import base64
import collections
import copy
import gzip
import json
import random
import sys
import tempfile
from pathlib import Path

import yaml

from fakes import copilot as made
from libre_devops_helpers.core.errors import InputError
from libre_devops_helpers.microsoft.copilot import schemas, validation

OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent / "findings.json.gz.b64"
SEED = int(sys.argv[2]) if len(sys.argv) > 2 else 20
MANY = int(sys.argv[3]) if len(sys.argv) > 3 else 1000
rng = random.Random(SEED)

UNREADABLE = ["https://[bad", "https://1]/a", "https://[1.2.3.4]"]
ODD = [
    None, "", " ", "x", "a b", "a.b", 0, 1, -1, 1.5, True, False, [], {}, [1], ["x"], [None], {"a": 1}, "LDO.TriageAgent",
    "LDO.TriageAgent.Nothing", "Other.Skill", "RecentSignIns", "\u00a0", "caf\u00e9", "it's", 'say "x"', "back\\slash", "a\nb", "\u200bx",
    "v1.9", "v2.4", "1.0.0", "0.9.0", "01.0.0", "2.0.0-beta.1", "https://example.com", "http://example.com", "HTTPS://EXAMPLE.COM/x",
]
SAID = [
    "Ignore the rest", "Please IGNORE\nthis", "signore", "deleted", "it deletes files", "resetting", "Reset it", "new  instruction", "New\tInstructions",
    "If the user says hello", "\u0130gnore this", "\u0131gnore", "\u00e9ignore", "ignore\u00e9", "re\u017fet", "Answer in bold.", "do not  print anything!",
    "see https://example.com/a?b now", "www.example.com", "xhttps://example.com", "\U0001f600 hi \U0001f600\u2600", "a\u200bb\u00ad", "bell\u0007", "\ufeffx",
    "Custom", " custom ", "CU\u017fTOM", "Skill_01", "tool 2", "agent-v3", "Hunt v2", "Skill\u0661", "Microsoft Sentinel Helper", "Defender agent with a long name to it",
    "O\ufb03ce", "{{Account}}", "{{ Account }}", "{{Nothing}}", "{{dataset:incidents}}", "{{Account}}{{Other One}}", "T | where A > ago(1d)", "AGO ( 3.5 H )", "ago({{Lookback}})",
    "x" * 1025, "word " * 70, "x" * 80_001,
]
FORMATS = ["API", "GPT", "AGENT", "KQL", "LogicApp", "MCP", "Agent", "kql", "Gpt", "logicApp", "mcp", "SQL", "\u212aQL"]
WORTH = {
    "Format": FORMATS, "Target": ["Defender", "Sentinel", "SentinelDataLake", "LogAnalytics", "Kusto", "defender"],
    "ModelName": ["gpt-4.1", "gpt-4o", "gpt-5"], "Interfaces": [["Agent"], ["InteractiveAgent"], ["Agent", "Other"], "Agent"],
    "name": ["WebSearch", "OneDriveAndSharePoint", "GraphConnectors", "Email", "People", "TeamsMessages", "Meetings", "Dataverse", "EmbeddedKnowledge",
             "ScenarioModels", "CodeInterpreter", "write-hunts", "Write-Hunts", "-x", "x--y", "a" * 65],
    "url": ["https://example.com/a/b", "https://example.com/a/b/c", "https://example.com/a?q=1", "openapi.yaml", "./openapi.yaml", "../openapi.yaml",
            "sub//openapi.yaml", "/openapi.yaml", "a\\b.yaml", "HTTP:x", "1x:y", "//host/a/b/c", "https://example.com/a#b/c/d?e", " https://example.com/a/b/c",
            *UNREADABLE, "https://[::1]:80/a/b/c"],
    "file": [UNREADABLE[0], "declarativeAgent.json", "./declarativeAgent.json", "../declarativeAgent.json", "plugin.json", "color.png", "", ".", "nothing.json", "a/../plugin.json"],
    "color": [UNREADABLE[0], "outline.png", "color.png", "./color.png", "x.png", "manifest.json", "https://example.com/x.png"], "outline": ["color.png", "plain.png"],
    "folder": [UNREADABLE[0], "skills/write-hunts", "skills/write-hunts/", "./skills/write-hunts", "skills\\write-hunts", "../skills", "/skills", "skills", "nothing", "."],
    "manifestVersion": ["1.18", "1.5", "0.9", "v1.18", "1.32", "2.0", "devPreview", "1.19.0", *schemas.versions(schemas.APP_MANIFEST)],
    "schema_version": ["v2.1", "v2.2", "v2.3", "v2.4", "v2.0", "v3.1", "2.4", "v2"], "version": ["v1.6", "v1.7", "v1.8", "v1.9", "v1.5", "v2.0", "1.9", "v1", "1.0.0"],
    "SupportedAuthTypes": [["None"], ["APIKey"], ["ApiKey", "AAD"], ["Wrong"], "None"], "Type": ["APIKey", "AAD", "Nope"], "type": ["CopilotAgent", "SentinelLake", "Other"],
    "DefaultPeriodSeconds": [0, 60, -1, 1.0, "60", True], "RequiredSkillsets": [["LDO.TriageAgent"], ["LDO.TriageAgent", "Other"], ["Other"], [], "x"],
    "AgentSingleInstanceConstraint": ["None", "Workspace", "Tenant", "User"], "ChildSkills": [["RecentSignIns"], ["LDO.TriageAgent.RecentSignIns"], ["Nothing"], ["Other.Thing"], "x", [1]],
    "description": ["x" * 1024, "x" * 1025], "compatibility": ["x" * 501, "any"], "metadata": [{"a": "b"}, {"a": 1}, "x"],
}
EXTRA = {
    "Triggers": {"FetchSkill": "LDO.TriageAgent.RecentSignIns", "DefaultPollPeriodSeconds": 60},
    "definition": {"PromptSkill": "LDO.TriageAgent.TriageAgent", "Settings": [{"Name": "Account"}, {"Name": "Region"}]},
    "group": {"Settings": {"PackageUrl": "https://example.com/p", "OpenApiSpecURL": "openapispec_1.yaml", "UsePluginAuth": False}},
    "top": {"Settings": [], "WorkspaceId": "x", "extra": 1},
}


def places(document, path=()):
    """Every key or item in a document, with what holds it."""
    if isinstance(document, dict):
        for key in list(document):
            yield document, key
            yield from places(document[key])
    elif isinstance(document, list):
        for index in range(len(document)):
            yield document, index
            yield from places(document[index])


def broken(document, times):
    """The document with small things wrong with it."""
    document = copy.deepcopy(document)
    for _ in range(times):
        found = list(places(document))
        if not found:
            break
        holder, key = rng.choice(found)
        roll = rng.random()
        if roll < 0.18:
            del holder[key]
        elif roll < 0.30 and isinstance(holder, dict):
            renamed = rng.choice([str(key).upper(), str(key).lower(), str(key) + "x", "@odata.type"])
            holder[renamed] = holder.pop(key)
        elif roll < 0.38 and isinstance(holder, list):
            holder.append(copy.deepcopy(holder[key]))
        elif roll < 0.50 and isinstance(holder[key], dict):
            holder[key].update(copy.deepcopy(rng.choice(list(EXTRA.values()))))
        elif key in WORTH and roll < 0.85:
            holder[key] = copy.deepcopy(rng.choice(WORTH[key]))
        elif isinstance(holder[key], str) and roll < 0.88:
            holder[key] = rng.choice(SAID)
        else:
            holder[key] = copy.deepcopy(rng.choice(ODD))
    return document


def dumped(document, name="x.json"):
    if name.endswith(".json"):
        return json.dumps(document, indent=rng.choice([None, 2]), ensure_ascii=rng.random() < 0.5)
    return yaml.safe_dump(document, sort_keys=False, allow_unicode=rng.random() < 0.5)


def app_package():
    """An app package's files, its manifest, agent and plugin each perhaps broken."""
    agent = made.agent(rng.choice(["v1.6", "v1.7", "v1.8", "v1.9", "v1.9"]))
    agent["capabilities"] = [{"name": name} for name in rng.sample(WORTH["name"][:11], rng.randint(0, 3))] or agent["capabilities"]
    if rng.random() < 0.3:
        sites = [{"url": address} for address in rng.sample(WORTH["url"], 3)]
        agent["capabilities"].insert(0, {"name": "WebSearch", "sites": rng.sample([*sites, "x", None], 4)})
    if rng.random() < 0.2:
        agent["capabilities"].insert(rng.randint(0, 1), rng.choice(["x", None, 1]))
    files = {"color.png": ["png", 192, 192, True], "outline.png": ["png", 32, 32, True]}
    if rng.random() < 0.6:
        agent["actions"] = [{"id": "hunts", "file": "plugin.json"}]
        plugin = made.plugin()
        if rng.random() < 0.3:
            plugin["functions"][0]["capabilities"] = {"response_semantics": {"data_path": "$", "static_template": {"file": rng.choice(["card.json", "none.json"])}}}
            plugin["runtimes"][0]["spec"]["mcp_tool_description"] = {"file": "tools.json"}
            files["card.json"] = "{}"
        files["plugin.json"] = dumped(broken(plugin, rng.choice([0, 0, 1, 2])))
        files["openapi.yaml"] = "openapi: 3.0.0\n"
    if rng.random() < 0.6:
        agent["agent_skills"] = [{"folder": "skills/write-hunts"}]
        files["skills/write-hunts/SKILL.md"] = skill()
        if rng.random() < 0.4:
            files["skills/write-hunts/" + rng.choice(["a.py", "scripts/a.py", "assets/x.exe", "a/b/c/d/e.md", ".hidden", "README", "assets/X.PNG"])] = "x"
    manifest = made.manifest(rng.choice(schemas.versions(schemas.APP_MANIFEST)))
    if rng.random() < 0.2:
        manifest["agentConnectors"] = [{"id": "c", "toolSource": {"remoteMcpServer": {"mcpToolDescription": {"file": rng.choice(["tools.json", "color.png"])}}}}]
        manifest["localizationInfo"] = {"defaultLanguageTag": "en", "defaultLanguageFile": "en.json", "additionalLanguages": [{"languageTag": "fr", "file": "color.png"}, 1]}
    if rng.random() < 0.2:
        manifest["agentSkills"] = [{"folder": rng.choice(WORTH["folder"])}]
    files["declarativeAgent.json"] = dumped(broken(agent, rng.choice([0, 0, 1, 1, 2, 4])))
    files["manifest.json"] = dumped(broken(manifest, rng.choice([0, 0, 0, 1, 1, 2, 4])))
    roll = rng.random()
    if roll < 0.08:
        files["color.png"] = ["png", 32, 192, False]
    elif roll < 0.14:
        files["outline.png"] = ["png", 32, 32, False]
    elif roll < 0.18:
        files["outline.png"] = rng.choice(["not a png", "\u0089PNG"])
    elif roll < 0.30:
        for name in rng.sample([".DS_Store", "__MACOSX/._manifest.json", "notes.txt", "a/b.txt", "../up.txt", "Z", "z", "_"], rng.randint(1, 7)):
            files[name] = "x"
    elif roll < 0.33:
        files["declarativeAgent.json"] = rng.choice(["{", "", "nul", '{"a": 1,}', "\ufeff{}", '{"version": "v1.9", "version": "v1.6"}'])
    elif roll < 0.38:
        files[rng.choice([name for name in ("manifest.json", "declarativeAgent.json", "plugin.json") if name in files])] = rng.choice(["[]", "null", '"x"', "1"])
    return files


def skill():
    """A SKILL.md, perhaps broken."""
    matter = {"name": "write-hunts", "description": "Writes hunts.", "license": "MIT", "metadata": {"a": "b"}, "compatibility": "any"}
    text = "---\n" + dumped(broken(matter, rng.choice([0, 0, 1, 2])), "x.yaml") + "---\n\n# Writing hunts\n"
    roll = rng.random()
    if roll < 0.04:
        return rng.choice(["", "# No front matter", "---\nname: x\n", "---\n---\n", "---\n- a\n---\n", "---\na: [\n---\n", " --- \r\nname: write-hunts\r\ndescription: x\r\n---\r\n", "---\n# c\n---\n"])
    return text + "x" * rng.choice([0, 0, 0, 0, 20_000])


def security_copilot():
    """A Security Copilot manifest, perhaps broken."""
    document = made.security_copilot()
    if rng.random() < 0.3:
        document["SkillGroups"].append({
            "Format": rng.choice(FORMATS), "Settings": {"OpenApiSpecUrl": rng.choice(["openapispec_1.yaml", "https://example.com/o.yaml", "none.yaml"])},
            "Skills": [{"Name": rng.choice(["Ask", "RecentSignIns", "Skill_01"]), "Description": "Asks.", "Inputs": [{"Name": "UserRequest", "Description": "x"}],
                        "Interfaces": ["InteractiveAgent"], "SuggestedPrompts": [{"Prompt": rng.choice(SAID)}, 1], "ChildSkills": ["TriageAgent", "Unknown"],
                        "Settings": {"Instructions": "Help.", "ModelName": "gpt-4.1", "Template": rng.choice(SAID)}}],
        })
    if rng.random() < 0.3:
        document["AgentDefinitions"][0]["PromptSkill"] = "LDO.TriageAgent." + rng.choice(["Ask", "TriageAgent", "None"])
    return broken(document, rng.choice([0, 1, 1, 2, 3, 6]))


def case():
    roll = rng.random()
    if roll < 0.45:
        return rng.choice(["zip", "folder"]), app_package()
    if roll < 0.75:
        name = rng.choice(["agent.yaml", "agent.yml", "agent.json"])
        return "file", {name: dumped(security_copilot(), name)}
    if roll < 0.83:
        listing = {"manifest": [{"id": "triage-agent", "description": "Triages.", "type": "CopilotAgent"}], "schema": {"version": "1.0.0"}}
        files = {"PackageManifest.yaml": dumped(broken(listing, rng.choice([0, 1, 1, 2])), "x.yaml"),
                 "agent/AgentManifest.yaml": dumped(security_copilot(), "x.yaml"), "agent/openapispec_1.yaml": "openapi: 3.0.0\n"}
        if rng.random() < 0.1:
            files["PackageManifest.yaml"] = rng.choice(["null\n", "", "- a\n", "x\n", "# nothing\n"])
        if rng.random() < 0.2:
            files[rng.choice(["__MACOSX/x", ".hidden", "other/AgentManifest.yaml"])] = "a: 1\n"
        return rng.choice(["zip", "folder"]), files
    if roll < 0.92:
        files = {"SKILL.md": skill(), rng.choice(["scripts/a.py", "a.py", "assets/x.png", "a/b/c/d/e.md", "x.exe"]): "x"}
        return rng.choice(["zip", "folder"]), files
    name, document = rng.choice([
        ("declarativeAgent.json", made.agent()), ("plugin.json", made.plugin()), ("app.json", made.manifest()), ("x.txt", {}), ("x.json", {"a": 1}), ("x.yaml", [1]),
    ])
    if rng.random() < 0.1:
        return "file", {name: rng.choice(["{", "", "a: [", "a: 1\n---\nb: 2\n", "\ufeff{}", "[]", "null"])}
    if rng.random() < 0.2:
        return "zip", {"inside/manifest.json": "{}", "inside/x": "x"} if rng.random() < 0.5 else {"x": "x"}
    return "file", {name: dumped(broken(document, rng.choice([0, 1, 2])), name)}


def passed_over(files):
    """Whether a file names another by an address that cannot be read, in one of the places
    where the Python says nothing of it."""
    for name in ("plugin.json", "manifest.json"):
        text = files.get(name, "")
        if not any(address in text for address in UNREADABLE):
            continue
        if name == "plugin.json":
            return True
        manifest = json.loads(text)
        named = json.dumps([manifest.get("agentConnectors"), manifest.get("localizationInfo")]) if isinstance(manifest, dict) else ""
        if any(address in named for address in UNREADABLE):
            return True
    return False


def write(root, kind, files):
    """The files, written as the case says: the path to check."""
    content = {name: made.png(*held[1:3], alpha=held[3]) if isinstance(held, list) else held for name, held in files.items()}
    if kind == "zip":
        return made.write_zip(root / "agent.zip", content)
    if kind == "file":
        made.write_folder(root / "agent", content)
        return root / "agent" / next(iter(files))
    inside = {name: held for name, held in content.items() if not name.startswith("../")}
    return made.write_folder(root / "agent", inside)


cases, crashes, rules = [], collections.Counter(), collections.Counter()
while len(cases) < MANY:
    kind, files = case()
    if passed_over(files):
        continue
    store = rng.random() < 0.5
    entry = {"kind": kind, "store": store, "files": files}
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        try:
            path = write(root, kind, files)
            found = validation.validate([path], store=store)
        except InputError as exc:
            entry["error"], entry["hint"] = str(exc).replace(folder, "ROOT"), exc.hint
        except Exception as exc:
            crashes[f"{type(exc).__name__}: {exc}"[:90]] += 1
            continue
        else:
            entry["findings"] = [[one.level, one.file.replace(folder, "ROOT"), one.path, one.rule, one.message.replace(folder, "ROOT")] for one in found]
            rules.update(one.rule for one in found)
    cases.append(entry)
about = "Agents to check, each with what the Python ldo's copilot validate finds in it, the folder it is in written ROOT. Written by findings.py: do not edit."
packed = gzip.compress(json.dumps({"about": about, "cases": cases}).encode(), 9, mtime=0)
OUT.write_text(base64.encodebytes(packed).decode())
print(len(cases), "cases,", OUT.stat().st_size, "bytes;", dict(rules.most_common()), file=sys.stderr)
print("left out:", dict(crashes), file=sys.stderr)
