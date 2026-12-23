package copilot

// Agent skills (the Agent Skills standard, agentskills.io): the rules Microsoft 365 Copilot
// documents for a skill folder, checked offline.
//
// A skill is a folder with SKILL.md at its root: YAML front matter with name (1 to 64
// lower-case letters, digits and single hyphens, the folder's own name) and description (1
// to 1,024 characters), then the instructions, under 20,000 characters. Its other files are
// of the types Microsoft lists, at most three folders deep, at most 25 MB each. An agent
// has at most 8 skills and 350 files across them; an Agent Builder upload is a zip of at
// most 50 MB with SKILL.md at its root. Sources: "Skills in declarative agents"
// (learn.microsoft.com/en-us/plugins/declarative-agent-skills) and the Agent Skills
// specification (agentskills.io/specification).
//
// Agent Builder refuses a script outside scripts/, which Microsoft does not document, so it
// is a Warn.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

const (
	maxSkills          = 8
	maxSkillFiles      = 350
	maxSkillDepth      = 3
	maxInstructions    = 20_000
	maxSkillName       = 64
	maxDescription     = 1024
	maxCompatibility   = 500
	frontMatterDivider = "---"
)

// The sizes a skill's file and its upload may be, as variables for a test to lower.
var (
	maxSkillFileBytes int64 = 25 << 20
	maxUploadBytes    int64 = 50 << 20
)

var (
	skillName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	// skillResources and skillScripts are the file types a skill takes.
	skillResources = []string{
		".json", ".xml", ".yaml", ".yml", ".ini", ".config", ".utf8", ".docx", ".doc", ".docm", ".pdf",
		".txt", ".rtf", ".md", ".ppt", ".pptx", ".ppsm", ".xlsx", ".xls", ".xlsm", ".csv", ".tsv",
		".html", ".htm", ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".log",
	}
	skillScripts = []string{".py", ".js", ".mjs", ".cjs", ".ts", ".mts", ".sh", ".bash"}
	// skillKeys are the keys of a skill's front matter.
	skillKeys = []string{"name", "description", "license", "compatibility", "metadata", "allowed-tools"}
)

// checkSkill checks the skill in folder of a package (nothing for its root), and gives how
// many files it has. named is the name its folder gives it, which its front matter's name
// must be; nothing for a zip, whose name is its own.
func checkSkill(from *bundle, folder string, report *report, named string) int {
	files := from.under(folder)
	where := ""
	if folder != "" {
		where = folder + "/"
	}
	file := report.file(from.name(where + skillFile))
	if at := slices.IndexFunc(files, func(found member) bool { return found.path == skillFile }); at < 0 {
		file.fail(nil, "skill-file", "a skill needs "+skillFile+" at its root")
	} else {
		checkSkillFile(files[at].data, file, named)
	}
	for _, found := range files {
		checkSkillMember(found.path, int64(len(found.data)), report.file(from.name(where+found.path)))
	}
	for _, found := range from.skipped {
		if inside, isUnder := strings.CutPrefix(found.path, where); isUnder {
			checkSkillMember(inside, found.size, report.file(from.name(found.path)))
		}
	}
	return len(files)
}

// checkUpload checks a skill as Agent Builder takes one: a zip with the skill at its root,
// 50 MB at most.
func checkUpload(from *bundle, report *report) {
	checkSkill(from, "", report, "")
	if from.zipped && from.size > maxUploadBytes {
		report.file(from.shown).fail(nil, "skill-size", "is "+megabytes(from.size)+"; Agent Builder takes 50 MB at most")
	}
}

// checkAgentTotal checks the limits an agent's skills share, given how many files each has:
// 8 skills, and 350 files between them.
func checkAgentTotal(files []int, file fileReport) {
	where := value.Path{"agent_skills"}
	if len(files) > maxSkills {
		file.fail(where, "skill-count", fmt.Sprintf("has %d skills; an agent has 8 at most", len(files)))
	}
	total := 0
	for _, count := range files {
		total += count
	}
	if total > maxSkillFiles {
		file.fail(where, "skill-files", fmt.Sprintf("its skills hold %d files between them; an agent's hold 350 at most", total))
	}
}

// frontMatter is the YAML front matter of a SKILL.md: an Input error saying what is wrong
// when it has none, or it cannot be read.
func frontMatter(text string) (value.Object, error) {
	lines := pytext.Lines(text)
	if len(lines) == 0 || util.PythonStrip(lines[0]) != frontMatterDivider {
		return nil, errs.Inputf("it does not start with YAML front matter between --- lines")
	}
	end := slices.IndexFunc(lines[1:], func(line string) bool { return util.PythonStrip(line) == frontMatterDivider })
	if end < 0 {
		return nil, errs.Inputf("its front matter has no closing --- line")
	}
	matter := strings.Join(lines[1:end+1], "\n")
	if matter == "" {
		matter = "{}"
	}
	parsed, err := yamlreader.Parse(matter)
	if err != nil {
		return nil, err
	}
	if len(parsed.Documents) > 0 {
		if found, isObject := parsed.Documents[0].(value.Object); isObject {
			return found, nil
		}
	}
	return nil, errs.Inputf("its front matter is not a map of keys")
}

func checkSkillFile(data []byte, file fileReport, named string) {
	text, isText := textOf(data)
	if !isText {
		file.fail(nil, "skill-front-matter", "it is not UTF-8 text")
		return
	}
	matter, err := frontMatter(text)
	if err != nil {
		file.fail(nil, "skill-front-matter", err.Error())
		return
	}
	if size := utf8.RuneCountInString(text); size > maxInstructions {
		file.fail(nil, "skill-size", "has "+pytext.Grouped(size)+" characters; SKILL.md is under 20,000")
	}
	checkSkillName(matter, file, named)
	checkSkillDescription(matter, file)
	checkOptionalKeys(matter, file)
}

func checkSkillName(matter value.Object, file fileReport, named string) {
	where := value.Path{"name"}
	name, _ := textAt(matter, "name")
	if name == "" {
		file.fail(where, "skill-name", "the front matter needs a name")
		return
	}
	if len(name) > maxSkillName || !skillName.MatchString(name) {
		file.fail(where, "skill-name", pytext.Repr(name)+" is not 1 to 64 lower-case letters, digits and single hyphens, "+
			"with no hyphen at either end")
	}
	if named != "" && name != named {
		file.fail(where, "skill-name", fmt.Sprintf("is %s, and its folder is %s: they match", pytext.Repr(name), pytext.Repr(named)))
	}
}

func checkSkillDescription(matter value.Object, file fileReport) {
	where := value.Path{"description"}
	description := at(matter, "description")
	if !filled(description) {
		file.fail(where, "skill-description", "the front matter needs a description")
		return
	}
	if size := utf8.RuneCountInString(description.(string)); size > maxDescription {
		file.fail(where, "skill-description", "has "+pytext.Grouped(size)+" characters; a description has 1,024 at most")
	}
}

func checkOptionalKeys(matter value.Object, file fileReport) {
	for _, pair := range matter {
		if !slices.Contains(skillKeys, pair.Key) {
			file.warn(value.Path{pair.Key}, "skill-front-matter", pair.Key+" is not a key the Agent Skills standard has")
		}
	}
	if compatibility, _ := textAt(matter, "compatibility"); utf8.RuneCountInString(compatibility) > maxCompatibility {
		file.fail(value.Path{"compatibility"}, "skill-front-matter", "has more than the 500 characters it may")
	}
	if metadata := at(matter, "metadata"); metadata != nil && !mapOfText(metadata) {
		file.fail(value.Path{"metadata"}, "skill-front-matter", "metadata is a map of text values")
	}
}

func mapOfText(held any) bool {
	object, isObject := held.(value.Object)
	for _, pair := range object {
		if _, isText := pair.Value.(string); !isText {
			return false
		}
	}
	return isObject
}

// checkSkillMember checks one file of a skill, by its path in the skill's folder.
func checkSkillMember(path string, size int64, file fileReport) {
	suffix := strings.ToLower(pathlib.Suffix(baseName(path)))
	shown := suffix
	if shown == "" {
		shown = "no suffix"
	}
	switch {
	case hidden(path):
		file.warn(nil, "skill-file-type", "a hidden file has no place in a skill")
	case slices.Contains(skillScripts, suffix):
		if !strings.HasPrefix(path, "scripts/") {
			file.warn(nil, "skill-scripts", "a script outside scripts/: Agent Builder has refused these as reference files")
		}
	case !slices.Contains(skillResources, suffix):
		file.fail(nil, "skill-file-type", shown+" is not a file type a skill takes")
	}
	if depthOf(path) > maxSkillDepth {
		file.fail(nil, "skill-depth", "is more than three folders deep in its skill")
	}
	if size > maxSkillFileBytes {
		file.fail(nil, "skill-size", "is "+megabytes(size)+"; a skill's file is 25 MB at most")
	}
}

func megabytes(size int64) string { return fmt.Sprintf("%.1f MB", float64(size)/(1<<20)) }
