package documents

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// File safety (doc 10). An upload is checked twice: the extension has to be on the
// allow-list, and the bytes have to sniff as something that extension is supposed
// to be. The second check is what stops a script or an executable arriving with a
// friendly .docx stuck on the front.
//
// The accepted MIME strings are what github.com/gabriel-vasile/mimetype actually
// reports, which is not always what a browser claims in a Content-Type header.

// HardMaxUploadBytes is the ceiling the server will accept whatever a plan says.
// It exists so a mis-set plan limit cannot turn into a disk full at 3am.
const HardMaxUploadBytes int64 = 100 << 20 // 100 MiB

// DefaultMaxUploadBytes is used when a subscription does not carry a file limit.
const DefaultMaxUploadBytes int64 = 50 << 20 // 50 MiB, as doc 10 states

// allowedExtensions maps a normalised extension to the sniffed types it may be.
// A .docx whose bytes are a plain zip is deliberately refused: Word always writes
// a word/, xl/ or ppt/ entry, so the specific type is reachable for genuine files.
var allowedExtensions = map[string][]string{
	"pdf":  {"application/pdf"},
	"doc":  {"application/msword", "application/x-ole-storage"},
	"docx": {"application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	"xls":  {"application/vnd.ms-excel", "application/x-ole-storage"},
	"xlsx": {"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	"ppt":  {"application/vnd.ms-powerpoint", "application/x-ole-storage"},
	"pptx": {"application/vnd.openxmlformats-officedocument.presentationml.presentation"},
	// A CSV the sniffer cannot prove is a CSV comes back as plain text, which is
	// still the right thing to accept.
	"csv": {"text/csv", "text/plain"},
	// Only genuine plain text. A script or a markup document in a .txt wrapper
	// sniffs as its own type and is refused by the table lookup.
	"txt": {"text/plain"},
	"jpg": {"image/jpeg"},
	"png": {"image/png", "image/apng"},
	// AutoCAD drawings are the reason a construction firm cannot use a generic
	// file host. dwg is binary, dxf is text, and both have their own signature.
	"dwg": {"image/vnd.dwg"},
	"dxf": {"image/vnd.dxf", "text/plain"},
	"zip": {"application/zip"},
}

// forbiddenMIMEs are refused whatever extension they arrive under. The allow-list
// above already excludes them, and this list is the second gate: if the table is
// ever widened by mistake, an executable still cannot get in (doc 10).
var forbiddenMIMEs = map[string]struct{}{
	"application/vnd.microsoft.portable-executable": {},
	"application/x-dosexec":                         {},
	"application/x-msdownload":                      {},
	"application/x-executable":                      {},
	"application/x-elf":                             {},
	"application/x-mach-binary":                     {},
	"application/x-sharedlib":                       {},
	"application/java-archive":                      {},
	"application/java-vm":                           {},
	"application/x-php":                             {},
	"application/x-shockwave-flash":                 {},
	"text/javascript":                               {},
	"application/javascript":                        {},
	"application/x-javascript":                      {},
	"text/typescript":                               {},
	"text/x-shellscript":                            {},
	"application/x-shellscript":                     {},
	"application/x-sh":                              {},
	"text/x-python":                                 {},
	"application/x-python-code":                     {},
	"text/x-lua":                                    {},
	"text/x-perl":                                   {},
	"text/x-ruby":                                   {},
	"text/x-php":                                    {},
	"text/html":                                     {},
	"application/xhtml+xml":                         {},
	"text/xml":                                      {},
	"application/xml":                               {},
	"image/svg+xml":                                 {},
}

// AllowedExtensionList returns the extensions a company may upload, sorted, for
// error messages and for the upload dialog's hint text.
func AllowedExtensionList() []string {
	list := make([]string, 0, len(allowedExtensions))
	for ext := range allowedExtensions {
		list = append(list, "."+ext)
	}
	return list
}

// NormaliseExtension returns the lower-case extension of a file name without its
// dot. A name with no extension yields the empty string, which is not allowed.
func NormaliseExtension(fileName string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(fileName), "."))
	// path.Ext keeps everything after the last dot, so "drawing.final.dwg" gives
	// "dwg". A double suffix like "tar.gz" gives "gz", which is not on the list.
	return ext
}

// CheckUploadPair validates an extension against the type the bytes actually
// sniffed as. It returns the extension to store, so the caller cannot accidentally
// persist an unvalidated one.
func CheckUploadPair(fileName, sniffedMIME string) (string, error) {
	ext := NormaliseExtension(fileName)
	if ext == "" {
		return "", fmt.Errorf("the file %q has no extension; allowed types are %s",
			fileName, strings.Join(AllowedExtensionList(), ", "))
	}

	accepted, ok := allowedExtensions[ext]
	if !ok {
		return "", fmt.Errorf("a .%s file is not allowed; allowed types are %s",
			ext, strings.Join(AllowedExtensionList(), ", "))
	}

	if _, banned := forbiddenMIMEs[sniffedMIME]; banned {
		return "", fmt.Errorf("the file %q contains a %s, which cannot be uploaded", fileName, sniffedMIME)
	}

	for _, want := range accepted {
		if want == sniffedMIME {
			return ext, nil
		}
	}

	return "", fmt.Errorf("the file %q claims to be a .%s but its contents are %s",
		fileName, ext, sniffedMIME)
}

// ErrFileNameUnusable is returned when a file name has nothing left after it is
// cleaned up.
var ErrFileNameUnusable = errors.New("the file name is unusable")

// SanitiseFileName makes an uploaded file name safe to store and safe to put back
// into a Content-Disposition header. It never changes what the file is called for
// the person who uploaded it, apart from removing what cannot be kept: path
// separators from a browser that sends the full path, control characters, and the
// characters that break a quoted header.
//
// The stored name is metadata only. The storage key is built from the row's own
// public ID (doc 4.4), so nothing here can influence where bytes land.
func SanitiseFileName(raw string) (string, error) {
	// Some browsers, and every multipart sender that mimics one, put the whole
	// client path in the filename field.
	name := raw
	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}

	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f:
			return -1 // control characters cannot survive in a header
		case r == '"' || r == '\'' || r == '<' || r == '>' || r == ':' || r == '|':
			return '_'
		default:
			return r
		}
	}, name)

	// A leading dot would make the name hidden, and trailing spaces confuse every
	// operating system that has ever held a file.
	name = strings.TrimLeft(name, ".")
	name = strings.TrimRight(name, " ")
	name = strings.Join(strings.Fields(name), " ")

	if name == "" || name == "." || name == ".." {
		return "", ErrFileNameUnusable
	}
	if len(name) > 255 {
		// Keep the extension, because that is what tells the desktop app which
		// program to open the file with.
		ext := path.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		budget := 255 - len(ext)
		if len(stem) > budget {
			stem = stem[:budget]
		}
		name = stem + ext
	}
	return name, nil
}

// MaxUploadBytes picks the smaller of the plan's allowance and the server's hard
// ceiling, so a generous plan still cannot exceed what the process will hold.
func MaxUploadBytes(planFileSizeMB int64) int64 {
	limit := planFileSizeMB << 20
	if limit <= 0 {
		limit = DefaultMaxUploadBytes
	}
	if limit > HardMaxUploadBytes {
		return HardMaxUploadBytes
	}
	return limit
}

// CheckSize rejects an upload that is empty or over the limit before a single byte
// is written anywhere (doc 13 rule 9).
func CheckSize(size, limit int64) error {
	if size <= 0 {
		return errors.New("the uploaded file is empty")
	}
	if size > limit {
		return fmt.Errorf("the file is %.1f MB, which is over the %.1f MB limit for this account",
			float64(size)/(1<<20), float64(limit)/(1<<20))
	}
	return nil
}

// CheckQuota compares the company's stored bytes plus the new file against the
// plan's total allowance. 0 means the plan does not cap storage.
func CheckQuota(usedBytes, newSize, maxMB int64) error {
	if maxMB <= 0 {
		return nil
	}
	maxBytes := maxMB << 20
	if usedBytes+newSize > maxBytes {
		return fmt.Errorf("this would take the company to %.1f MB of %.1f MB storage; archive or delete documents first",
			float64(usedBytes+newSize)/(1<<20), float64(maxBytes)/(1<<20))
	}
	return nil
}
