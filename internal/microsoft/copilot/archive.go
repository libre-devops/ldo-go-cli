package copilot

// Zips, which are another's input: read into memory and never written out, so a path in
// one (../../x, or one from the root) is a name and nothing more. What one holds is taken
// from the data, not from what its directory says of it: a file longer than it says is a
// bad zip, and one that unpacks to more than any package could be is refused.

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

// maxUnpacked is the most a zip's files may come to between them: eight of the biggest
// files read, and ten times what an Agent Builder upload may be.
var maxUnpacked int64 = 512 << 20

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
		return target{}, errs.Inputf("%s cannot be read as a zip: %s", path, err)
	}
	return zipTarget(found), nil
}

// zipTarget is a zip's files as the package the file at its root says it is.
func zipTarget(found *bundle) target {
	for _, marker := range markers {
		if found.has(marker.file) {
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
		data, err := unpacked(entry, name)
		if err != nil {
			return err
		}
		if left -= int64(len(data)); left < 0 {
			return errs.Inputf("it unpacks to more than %d MB", maxUnpacked>>20)
		}
		found.add(name, data)
	}
	return nil
}

var errNotZip error = errs.Inputf("File is not a zip file")

// notZip is why a file cannot be read as a zip, in the Python's words for one that is not a
// zip at all.
func notZip(err error) error {
	if errors.Is(err, zip.ErrFormat) {
		return errNotZip
	}
	return err
}

// unpacked is one file's data: an error when it is encrypted, compressed in a way this does
// not read, or not what the zip says it is.
func unpacked(entry *zip.File, name string) ([]byte, error) {
	if entry.Flags&encryptedFlag != 0 {
		return nil, errs.Inputf("%s is encrypted", util.PythonRepr(name))
	}
	reader, err := entry.Open()
	if errors.Is(err, zip.ErrAlgorithm) {
		return nil, errs.Inputf("%s is compressed with method %d, which this does not read", util.PythonRepr(name), entry.Method)
	}
	if err != nil {
		return nil, badData(name)
	}
	defer reader.Close()
	data := make([]byte, entry.UncompressedSize64) // no more than maxFile
	_, err = io.ReadFull(reader, data)
	longer, ended := reader.Read(make([]byte, 1))
	// The reader takes a sum of 0 for one not given, and passes the file.
	if err != nil || longer > 0 || !errors.Is(ended, io.EOF) || crc32.ChecksumIEEE(data) != entry.CRC32 {
		return nil, badData(name)
	}
	return data, nil
}

func badData(name string) error {
	return errs.Inputf("Bad CRC-32 for file %s", util.PythonRepr(name))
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
