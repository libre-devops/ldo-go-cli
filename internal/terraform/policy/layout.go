package policy

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
)

// The layout of policy and test files: the one terraform fmt gives Terraform's own.
//
// terraform fmt passes over these files, going by their ending, and tfpolicy has no command
// for it. So each is formatted in a copy whose name has an ending terraform fmt takes.

// Laid is a file, and its Text in the layout of terraform fmt. When terraform cannot read it,
// it is Refused, with no Text, and Said is what terraform says of it.
type Laid struct {
	Path    string
	File    textfiles.File
	Text    string
	Refused bool
	Said    string
}

// Formatted reports whether the file has that layout already.
func (l Laid) Formatted() bool { return !l.Refused && l.Text == l.File.Text }

// Format is every policy and test file of tree in that layout, written where it was not if
// write is set. A Command error, with none of them written, when the tool, terraform or tofu,
// cannot read one.
func Format(ctx context.Context, tool *process.Command, tree *Tree, write bool) ([]Laid, error) {
	laid, err := layOut(ctx, tool, tree.Sources)
	if err != nil {
		return nil, err
	}
	var unread []string
	for index, item := range laid {
		if item.Refused {
			unread = append(unread, whyUnread(tree.Sources[index], item))
		}
	}
	if len(unread) > 0 {
		return nil, errs.Commandf("%s fmt cannot read every file, so none is changed:\n%s", tool.Name, strings.Join(unread, "\n")).
			WithHint("put right what it says, then run it again")
	}
	for _, item := range laid {
		if write && !item.Formatted() {
			if err := textfiles.Write(item.File, item.Text); err != nil {
				return nil, err
			}
		}
	}
	return laid, nil
}

// whyUnread is why a file cannot be read: in one line when it is known here, as terraform
// says dozens for a string that is not closed; else what terraform says.
func whyUnread(source *Source, laid Laid) string {
	if source.Err != nil {
		return source.Path + ": " + source.Err.Error()
	}
	return laid.Said
}

// unformatted is the files of tree that the tool would lay out otherwise, apart from any that
// cannot be read, which Lint finds.
func unformatted(ctx context.Context, tool *process.Command, tree *Tree) (Report, error) {
	var sources []*Source
	for _, source := range tree.Sources {
		if source.Err == nil {
			sources = append(sources, source)
		}
	}
	laid, err := layOut(ctx, tool, sources)
	report := Report{}
	for _, item := range laid {
		message := fmt.Sprintf("it is not in the layout %s fmt gives. %s puts it right.", tool.Name, brand.Suggest("terraform policy fmt"))
		switch {
		case item.Formatted():
			continue
		case item.Refused:
			message = tool.Name + " fmt cannot read it. Put right what it says."
			report.Said = append(report.Said, item.Said)
		}
		report.Findings = append(report.Findings, Finding{Check: checkFmt, Path: item.Path, Rule: NotFormatted, Message: message})
	}
	return report, err
}

// layOut is the files of sources as the tool lays them out. None is changed.
func layOut(ctx context.Context, tool *process.Command, sources []*Source) ([]Laid, error) {
	laid := make([]Laid, len(sources))
	for index, source := range sources {
		path := source.Path
		if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			path = resolved(path) // so that it is written where it is, and stays linked
		}
		file, err := textfiles.Read(path)
		if err != nil {
			return nil, err
		}
		laid[index] = Laid{Path: source.Path, File: file}
	}
	err := scratch(false, func(folder string) error {
		copies := make([]string, len(laid))
		for index, item := range laid {
			var err error
			if copies[index], err = copyToFormat(filepath.Join(folder, fmt.Sprintf("%06d", index)), item.File); err != nil {
				return err
			}
		}
		refused, err := format(ctx, tool, folder, copies)
		if err != nil {
			return err
		}
		for index, copied := range copies {
			if said, is := refused[copied]; is {
				laid[index].Refused, laid[index].Said = true, renamed(said, copied, laid[index].Path)
				continue
			}
			formatted, err := textfiles.Read(copied)
			if err != nil {
				return err
			}
			laid[index].Text = formatted.Text
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return laid, nil
}

// renamed is what terraform said of a copy, said of the file at path. It calls the copy "on",
// then the way there from the current folder.
func renamed(said, copied, path string) string {
	name := filepath.Join(filepath.Base(filepath.Dir(copied)), filepath.Base(copied))
	return regexp.MustCompile(`\bon .*`+regexp.QuoteMeta(name)).ReplaceAllLiteralString(said, "on "+path)
}

// copyToFormat is a copy of file in a new folder of its own, by its own name. terraform passes
// over a name that starts with a dot.
func copyToFormat(folder string, file textfiles.File) (string, error) {
	if err := os.Mkdir(folder, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(folder, strings.TrimLeft(filepath.Base(file.Path), ".")+".tf")
	return path, os.WriteFile(path, []byte(file.Text), 0o644)
}

// format formats every copy in folder: those the tool cannot read, each with what it says.
func format(ctx context.Context, tool *process.Command, folder string, copies []string) (map[string]string, error) {
	together, err := fmtIn(ctx, tool, folder, "-recursive")
	if err != nil || together.Code == 0 {
		return nil, err
	}
	// One it cannot read fails the run, so each is tried alone. So is one there is nothing
	// wrong with: when that fails too, it is the tool that does not work.
	sound, err := copyToFormat(filepath.Join(folder, "control"), textfiles.File{Path: "control", Text: "a = 1\n"})
	if err != nil {
		return nil, err
	}
	control, err := fmtIn(ctx, tool, filepath.Dir(sound))
	if err != nil {
		return nil, err
	}
	if control.Code != 0 {
		return nil, errs.Commandf("%s fmt failed: %s", tool.Name, tool.Clean(control.Text())).
			WithHint("check that %s works by itself", tool.Name)
	}
	refused := map[string]string{}
	for _, copied := range copies {
		alone, err := fmtIn(ctx, tool, filepath.Dir(copied))
		if err != nil {
			return nil, err
		}
		if alone.Code != 0 {
			refused[copied] = alone.Text()
		}
	}
	return refused, nil
}

// fmtIn formats the copies in folder. -chdir would name it too, but a version manager, such as
// tenv, then looks there for the version to run, and misses the one the module asks for.
//
// terraform makes its own way to the folder from PWD, which goes wrong when a link led to the
// current folder, so it is told where that really is.
func fmtIn(ctx context.Context, tool *process.Command, folder string, options ...string) (process.Outcome, error) {
	args := append([]string{"fmt", "-list=false"}, options...)
	return tool.AttemptWith(ctx, []string{"PWD=" + resolved(".")}, append(args, folder)...)
}
