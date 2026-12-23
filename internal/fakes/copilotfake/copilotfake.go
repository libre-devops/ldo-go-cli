// Package copilotfake is Copilot agents to check: a Microsoft 365 Copilot app package that
// passes, the parts it is made of, and Security Copilot manifests, written to a folder or a
// zip.
package copilotfake

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// AppID is the id in Manifest.
const AppID = "bbbbbbbb-0000-0000-0000-00000000000a"

// PNG is an image of width by height: with an alpha channel, or without.
func PNG(width, height uint32, alpha bool) string {
	channels, colourType := uint32(3), byte(2)
	if alpha {
		channels, colourType = 4, 6
	}
	header := binary.BigEndian.AppendUint32(nil, width)
	header = binary.BigEndian.AppendUint32(header, height)
	header = append(header, 8, colourType, 0, 0, 0)
	var pixels bytes.Buffer
	packed := zlib.NewWriter(&pixels)
	_, _ = packed.Write(bytes.Repeat(append([]byte{0}, make([]byte, width*channels)...), int(height)))
	_ = packed.Close()
	return "\x89PNG\r\n\x1a\n" + chunk("IHDR", header) + chunk("IDAT", pixels.Bytes()) + chunk("IEND", nil)
}

func chunk(kind string, data []byte) string {
	body := append([]byte(kind), data...)
	framed := append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), body...)
	return string(binary.BigEndian.AppendUint32(framed, crc32.ChecksumIEEE(body)))
}

// Files is a package's files, by their paths in it.
type Files map[string]string

// names is the files' paths, in order.
func (f Files) names() []string {
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// With is the files with others added, or put in the place of those of their names.
func (f Files) With(others Files) Files {
	all := Files{}
	for _, files := range []Files{f, others} {
		for name, text := range files {
			all[name] = text
		}
	}
	return all
}

// Without is the files but those named.
func (f Files) Without(names ...string) Files {
	all := f.With(nil)
	for _, name := range names {
		delete(all, name)
	}
	return all
}

// Folder writes the files under folder, made if need be, and is folder.
func (f Files) Folder(t testing.TB, folder string) string {
	t.Helper()
	for name, text := range f {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// Zip writes the files zipped at path, in the order of their names, and is path.
func (f Files) Zip(t testing.TB, path string) string {
	t.Helper()
	var packed bytes.Buffer
	archive := zip.NewWriter(&packed)
	for _, name := range f.names() {
		file, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(f[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return Files{filepath.Base(path): packed.String()}.Folder(t, filepath.Dir(path)) + string(filepath.Separator) + filepath.Base(path)
}

// Replaced is text with old, which must be in it, replaced by changed, for a document with
// one thing different.
func Replaced(t testing.TB, text, old, changed string) string {
	t.Helper()
	if !strings.Contains(text, old) {
		t.Fatalf("%q is not in the text to change", old)
	}
	return strings.Replace(text, old, changed, 1)
}

// Manifest is an app manifest of version (1.25) that its schema takes, with one declarative
// agent.
func Manifest(version string) string {
	return strings.ReplaceAll(`{
  "$schema": "https://developer.microsoft.com/json-schemas/teams/vVERSION/MicrosoftTeams.schema.json",
  "manifestVersion": "VERSION",
  "version": "1.0.0",
  "id": "`+AppID+`",
  "developer": {
    "name": "Libre DevOps",
    "websiteUrl": "https://example.com",
    "privacyUrl": "https://example.com/privacy",
    "termsOfUseUrl": "https://example.com/terms"
  },
  "icons": {"color": "color.png", "outline": "outline.png"},
  "name": {"short": "Hunt Author", "full": "Hunt Author for Defender XDR"},
  "description": {
    "short": "Writes hunting queries",
    "full": "Writes and explains advanced hunting queries for Defender XDR."
  },
  "accentColor": "#FFFFFF",
  "copilotAgents": {"declarativeAgents": [{"id": "hunt", "file": "declarativeAgent.json"}]}
}`, "VERSION", version)
}

// Agent is a declarative agent of version (v1.9) that its schema takes.
func Agent(version string) string {
	return strings.ReplaceAll(`{
  "$schema": "https://developer.microsoft.com/json-schemas/copilot/declarative-agent/VERSION/schema.json",
  "version": "VERSION",
  "name": "Hunt Author",
  "description": "Writes hunting queries for Defender XDR.",
  "instructions": "Write KQL for Defender XDR advanced hunting. Explain each step.",
  "conversation_starters": [
    {"title": "Failed sign-ins", "text": "Write a hunt for failed sign-ins"},
    {"title": "New services", "text": "Write a hunt for new services"},
    {"title": "Explain", "text": "Explain this query"}
  ],
  "capabilities": [{"name": "WebSearch", "sites": [{"url": "https://learn.microsoft.com"}]}]
}`, "VERSION", version)
}

// Plugin is an API plugin 2.4 with one function, its OpenAPI description beside it.
const Plugin = `{
  "$schema": "https://developer.microsoft.com/json-schemas/copilot/plugin/v2.4/schema.json",
  "schema_version": "v2.4",
  "name_for_human": "Hunt Author",
  "namespace": "hunts",
  "description_for_human": "Reads saved hunts.",
  "functions": [{"name": "listHunts", "description": "Lists the saved hunts."}],
  "runtimes": [
    {
      "type": "OpenApi",
      "auth": {"type": "None"},
      "spec": {"url": "openapi.yaml"},
      "run_for_functions": ["listHunts"]
    }
  ]
}`

// Skill is a SKILL.md, named for a folder write-hunts.
const Skill = "---\nname: write-hunts\ndescription: Writes hunts.\n---\n\n# Writing hunts\n\nStart here.\n"

// Package is the files of an app package that passes.
func Package() Files {
	return Files{
		"manifest.json":         Manifest("1.25"),
		"declarativeAgent.json": Agent("v1.9"),
		"color.png":             PNG(192, 192, true),
		"outline.png":           PNG(32, 32, true),
	}
}

// SecurityCopilot is a Security Copilot manifest that passes.
const SecurityCopilot = `Descriptor:
  Name: LDO.TriageAgent
  DisplayName: Triage Agent
  Description: Triages incidents from the incident queue.
  Settings:
    - {Name: TenantId, Label: Tenant}
    - {Name: SubscriptionId, Label: Subscription}
    - {Name: ResourceGroupName, Label: Resource group}
    - {Name: WorkspaceName, Label: Workspace}
SkillGroups:
  - Format: AGENT
    Skills:
      - Name: TriageAgent
        Description: Triages one incident.
        Interfaces: [Agent]
        Inputs:
          - {Name: IncidentId, Description: The incident to triage.}
        Settings:
          Instructions: Read the incident, then say what it is.
        ChildSkills: [RecentSignIns]
  - Format: KQL
    Skills:
      - Name: RecentSignIns
        Description: Sign-ins for an account in a window.
        Inputs:
          - {Name: Account, Description: The account's UPN.}
          - {Name: Lookback, Description: "How far back, such as 1d."}
        Settings:
          Target: Sentinel
          TenantId: "{{TenantId}}"
          SubscriptionId: "{{SubscriptionId}}"
          ResourceGroupName: "{{ResourceGroupName}}"
          WorkspaceName: "{{WorkspaceName}}"
          Template: |
            SigninLogs
            | where TimeGenerated > ago({{Lookback}})
            | where UserPrincipalName =~ '{{Account}}'
            | project TimeGenerated, UserPrincipalName, ResultType
AgentDefinitions:
  - Name: TriageAgent
    DisplayName: Triage Agent
    Description: Triages incidents from the incident queue.
    Publisher: Libre DevOps
    Product: Triage
    RequiredSkillsets: [LDO.TriageAgent]
    AgentSingleInstanceConstraint: Workspace
    Triggers:
      - {Name: Default, DefaultPeriodSeconds: 0, ProcessSkill: LDO.TriageAgent.TriageAgent}
`

// StoreManifest is a Security Store package's own manifest.
const StoreManifest = `manifest:
  - id: triage-agent
    description: Triages incidents.
    type: CopilotAgent
schema:
  version: "1.0.0"
`
