package copilot

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// skillMD is a SKILL.md for a folder write-hunts, with a key of its front matter another.
func skillMD(t *testing.T, key, held string) string {
	t.Helper()
	matter := read(t, "{name: write-hunts, description: Writes hunts.}").(yamltext.Ordered)
	if key != "" {
		matter = matter.Set(key, read(t, held))
	}
	return "---\n" + jsontext.Dumps(matter, 2) + "\n---\n\n# Writing hunts\n"
}

func skillFindings(t *testing.T, files copilotfake.Files) []Finding {
	t.Helper()
	return validated(t, false, folderOf(t, "write-hunts", files))
}

// ruled is the level and the rule of each finding.
func ruled(findings []Finding) []string {
	found := []string{}
	for _, one := range findings {
		found = append(found, one.Level+" "+one.Rule)
	}
	return found
}

func TestASkillThatKeepsTheRulesHasNoFindings(t *testing.T) {
	files := copilotfake.Files{"SKILL.md": skillMD(t, "metadata", "{owner: soc}"), "scripts/run.py": "print(1)\n", "references/kql.md": "notes", "assets/table.csv": "a,b\n"}
	if found := skillFindings(t, files); len(found) > 0 {
		t.Errorf("a folder: %+v", found)
	}
	if found := validated(t, false, zipOf(t, "write-hunts.zip", files)); len(found) > 0 {
		t.Errorf("a zip: %+v", found)
	}
}

func TestTheFrontMatterKeepsTheStandard(t *testing.T) {
	const name, map_ = "is not 1 to 64 lower-case letters", "metadata is a map of text values"
	for _, tc := range []struct{ key, held, want string }{
		{"name", "Write_Hunts", name}, {"name", "-write", name}, {"name", strings.Repeat("a", 65), name}, {"name", "''", "the front matter needs a name"},
		{"description", "' '", "the front matter needs a description"}, {"description", strings.Repeat("d", 1025), "a description has 1,024 at most"},
		{"compatibility", strings.Repeat("c", 501), "more than the 500 characters"}, {"metadata", "{a: 1}", map_}, {"metadata", "x", map_},
	} {
		found := skillFindings(t, copilotfake.Files{"SKILL.md": skillMD(t, tc.key, tc.held)})
		if len(found) != 1 || found[0].Level != Fail || !strings.Contains(found[0].Message, tc.want) {
			t.Errorf("%s: %.20s: %+v", tc.key, tc.held, found)
		}
	}
	found := skillFindings(t, copilotfake.Files{"SKILL.md": skillMD(t, "tools", "1")})
	if len(found) != 1 || found[0].Level != Warn || found[0].Message != "tools is not a key the Agent Skills standard has" {
		t.Errorf("a key of its own: %+v", found)
	}
}

func TestFrontMatterThatCannotBeRead(t *testing.T) {
	for text, want := range map[string]string{
		"# No front matter\n": "does not start with YAML front matter", "---\nname: x\n": "has no closing --- line",
		"---\n- a\n---\n": "is not a map of keys", "\xff\xfe": "it is not UTF-8 text",
	} {
		found := skillFindings(t, copilotfake.Files{"SKILL.md": text})
		if len(found) != 1 || found[0].Level != Fail || found[0].Rule != "skill-front-matter" || !strings.Contains(found[0].Message, want) {
			t.Errorf("%q: %+v", text, found)
		}
	}
}

func TestTheFilesOfASkill(t *testing.T) {
	files := copilotfake.Files{"SKILL.md": copilotfake.Skill}
	long := files.With(copilotfake.Files{"SKILL.md": copilotfake.Skill + strings.Repeat("x", 20_000)})
	if found := ruled(skillFindings(t, long)); !reflect.DeepEqual(found, []string{"FAIL skill-size"}) {
		t.Errorf("a long SKILL.md: %v", found)
	}
	found := ruled(skillFindings(t, files.With(copilotfake.Files{
		"run.sh": "echo", "config.toml": "a = 1", "Makefile": "all:", ".env": "SECRET=1", "a/b/c/d/deep.md": "x",
	})))
	slices.Sort(found)
	want := []string{"FAIL skill-depth", "FAIL skill-file-type", "FAIL skill-file-type", "WARN skill-file-type", "WARN skill-scripts"}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("odd files: %v", found)
	}
}

func TestASkillFileAndAnUploadHaveTheirSizes(t *testing.T) {
	lowered(t, &maxSkillFileBytes, 10)
	lowered(t, &maxUploadBytes, 10)
	files := copilotfake.Files{"SKILL.md": copilotfake.Skill, "big.md": strings.Repeat("x", 11)}
	// SKILL.md and big.md are each over the limit, and so is the zip.
	if found := ruled(validated(t, false, zipOf(t, "write-hunts.zip", files))); !reflect.DeepEqual(found, []string{"FAIL skill-size", "FAIL skill-size", "FAIL skill-size"}) {
		t.Errorf("found %v", found)
	}
	lowered(t, &maxFile, 10)
	found := ruled(skillFindings(t, copilotfake.Files{"SKILL.md": "x", "big.md": files["big.md"]}))
	if !slices.Contains(found, "FAIL skill-size") {
		t.Errorf("too big to read: %v", found)
	}
}

func TestASkillIsInAFolderOfItsName(t *testing.T) {
	noted, held := &report{}, newBundle("app")
	held.add("skills/hunts/SKILL.md", []byte(copilotfake.Skill))
	held.add("skills/bare/a.md", []byte("x"))
	if hunts, bare := checkSkill(held, "skills/hunts", noted, "hunts"), checkSkill(held, "skills/bare", noted, "bare"); hunts != 1 || bare != 1 {
		t.Errorf("counted %d and %d files", hunts, bare)
	}
	if len(noted.findings) != 2 || noted.findings[0].Message != "is 'write-hunts', and its folder is 'hunts': they match" || noted.findings[1].Rule != "skill-file" {
		t.Errorf("noted %+v", noted.findings)
	}
}

func TestAnAgentHas8SkillsAnd350FilesBetweenThem(t *testing.T) {
	noted := &report{}
	checkAgentTotal(slices.Repeat([]int{50}, 9), noted.file("declarativeAgent.json"))
	if found := ruled(noted.findings); !reflect.DeepEqual(found, []string{"FAIL skill-count", "FAIL skill-files"}) {
		t.Errorf("found %v", found)
	}
}
