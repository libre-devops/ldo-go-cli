package copilot

// Zips, which are another's input: read into memory and never written out, so a path in
// one (../../x, or one from the root) is a name and nothing more. What one holds is taken
// from the data, not from what its directory says of it: a zip with a file longer than it
// says cannot be read, and one that unpacks to more than any package could be is refused.

import (
	"archive/zip"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// maxUnpacked is the most a zip's files may come to between them: four of the biggest files
// read, and five times what an Agent Builder upload may be.
var maxUnpacked int64 = 256 << 20

// encryptedFlag marks a file of a zip that needs a password.
const encryptedFlag = 0x1

// readZip is a zip, as the package its root says it is: unknown when its root says nothing.
func readZip(path string) (target, error) {
	file, err := os.Open(path)
	if err != nil {
		return target{}, unreadable(path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return target{}, unreadable(path, err)
	}
	found, err := unpackAt(path, file, info.Size())
	if err != nil {
		return target{}, badZip(path, err)
	}
	return zipTarget(found), nil
}

// badZip is the error for a zip that unpackAt could not read.
func badZip(path string, err error) error {
	if errors.Is(err, errTooBig) {
		return errs.Inputf("%s is too big to check", path).WithHint("it unpacks to more than %d MB", maxUnpacked>>20)
	}
	return errs.Inputf("%s cannot be read as a zip: %s", path, err)
}

// zipTarget is a zip's files as the package the file at its root says it is, one too big to
// read included.
func zipTarget(found *bundle) target {
	for _, marker := range markers {
		if found.has(marker.file) || found.tooBig(marker.file) {
			return target{kind: marker.kind, bundle: found}
		}
	}
	return target{bundle: found}
}

// unpackAt is the files of the zip that is in path.
func unpackAt(path string, from io.ReaderAt, size int64) (*bundle, error) {
	found := newBundle(path)
	found.zipped, found.size = true, size
	return found, unpack(found, from, size)
}

// unpack reads a zip's files into found: the names alone of those too big to check.
func unpack(found *bundle, from io.ReaderAt, size int64) error {
	archive, err := zip.NewReader(from, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return notZip(err)
	}
	left := maxUnpacked
	for _, entry := range archive.File {
		name, err := entryName(entry)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, "/") {
			continue
		}
		if size := int64(min(entry.UncompressedSize64, 1<<62)); size > maxFile {
			found.skipped = append(found.skipped, skipped{name, size})
			continue
		}
		// What it says it holds is what it is held to.
		if left -= int64(entry.UncompressedSize64); left < 0 {
			return errTooBig
		}
		data, err := unpacked(entry, name)
		if err != nil {
			return err
		}
		found.add(name, data)
	}
	return nil
}

var (
	errNotZip error = errs.Inputf("File is not a zip file")
	errTooBig error = errs.Inputf("it unpacks to more than any package holds")
)

// notZip is why a file cannot be read as a zip, in the Python's words for one that is not a
// zip at all.
func notZip(err error) error {
	if errors.Is(err, zip.ErrFormat) {
		return errNotZip
	}
	return err
}

// unpacked is one file's data: an error, in the Python's words where it has any fit to show,
// when it is encrypted, compressed in a way this does not read, or not what the zip says
// it is.
func unpacked(entry *zip.File, name string) ([]byte, error) {
	if entry.Flags&encryptedFlag != 0 {
		return nil, errs.Inputf("File %s is encrypted, password required for extraction", util.PythonRepr(name))
	}
	reader, err := entry.Open()
	if errors.Is(err, zip.ErrAlgorithm) {
		return nil, errs.Inputf("That compression method is not supported")
	}
	if err != nil {
		return nil, errs.Inputf("%s cannot be unpacked", name)
	}
	defer reader.Close()
	size := int(entry.UncompressedSize64) // no more than maxFile
	data := make([]byte, size+1)
	held, err := io.ReadFull(reader, data)
	ended := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
	switch {
	case ended && held < size:
		return nil, errs.Inputf("%s is not the size it says it is", name)
	// The reader takes a sum of 0 for one not given, and passes the file.
	case ended && crc32.ChecksumIEEE(data[:size]) == entry.CRC32:
		return data[:size:size], nil
	case ended, err == nil, errors.Is(err, zip.ErrChecksum), errors.Is(err, zip.ErrFormat):
		return nil, errs.Inputf("Bad CRC-32 for file %s", util.PythonRepr(name))
	}
	return nil, errs.Inputf("%s cannot be unpacked", name)
}

// entryName is a file's name in a zip: UTF-8, or the character set zips had before it (code
// page 437) when it does not say that it is, up to any null.
func entryName(entry *zip.File) (string, error) {
	const saysUTF8 = 0x800
	name := entry.Name
	switch {
	case !entry.NonUTF8:
	case entry.Flags&saysUTF8 != 0 && !utf8.ValidString(name):
		return "", errs.Inputf("a file's name in it is not UTF-8")
	default:
		name = fromCodePage437(name)
	}
	name, _, _ = strings.Cut(name, "\x00")
	return name, nil
}

// codePage437 is the characters of code page 437 past ASCII.
var codePage437 = []rune("ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐" +
	"└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0")

func fromCodePage437(name string) string {
	var out strings.Builder
	for _, held := range []byte(name) {
		if held < 0x80 {
			out.WriteByte(held)
			continue
		}
		out.WriteRune(codePage437[held-0x80])
	}
	return out.String()
}
