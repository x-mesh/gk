package secrets

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ArchiveSeparator joins an archive path and the path of a file inside it,
// as in app.jar!BOOT-INF/classes/application.yml. Gitleaks reports archive
// entries the same way, so a path allowlist written for it matches here too.
const ArchiveSeparator = "!"

// BinarySniff is how far git looks for a NUL byte to call a file binary.
const BinarySniff = 8000

// LooksBinary reports whether data is binary by the test git uses: a NUL
// byte in the first 8000 bytes.
func LooksBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), BinarySniff)], 0) >= 0
}

// DecodeUTF16 returns data as UTF-8 when it starts with a UTF-16 byte order
// mark, and false otherwise. Git calls such a file binary, because its ASCII
// characters hold NUL bytes, yet Windows tools such as PowerShell write text
// this way. An odd last byte and an unpaired surrogate become U+FFFD. Text
// without a byte order mark is not guessed at.
func DecodeUTF16(data []byte) (string, bool) {
	var order binary.ByteOrder
	switch {
	case len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE:
		order = binary.LittleEndian
	case len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF:
		order = binary.BigEndian
	default:
		return "", false
	}
	body := data[2:]
	units := make([]uint16, len(body)/2)
	for i := range units {
		units[i] = order.Uint16(body[2*i:])
	}
	s := string(utf16.Decode(units))
	if len(body)%2 == 1 {
		s += "\uFFFD"
	}
	return s, true
}

// ArchiveExts are the lowercase name endings that IsArchive accepts: the zip
// formats of Java, Android, Python, .NET, iOS, and VS Code packages, and tar
// files, plain or compressed with gzip.
var ArchiveExts = []string{
	".jar", ".war", ".ear", ".zip", ".apk", ".aar", ".whl", ".egg", ".nupkg", ".ipa", ".vsix",
	".tar", ".tar.gz", ".tgz",
}

// IsArchive reports whether path names an archive that the secret scan
// opens. Gitleaks identifies archives by name and does not treat .jar, .war,
// or .ear as zip files, so it never reads the configuration packed into a
// Java build.
func IsArchive(p string) bool {
	l := strings.ToLower(p)
	return slices.ContainsFunc(ArchiveExts, func(ext string) bool {
		return len(l) > len(ext) && strings.HasSuffix(l, ext)
	})
}

// OpensAsZip reports whether archive/zip can open data as a zip file.
func OpensAsZip(data []byte) bool {
	_, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	return err == nil || errors.Is(err, zip.ErrInsecurePath)
}

// OpensAsArchive reports whether data opens as a zip file, or starts as a
// gzip stream or a tar file.
func OpensAsArchive(data []byte) bool { return isGzip(data) || isTar(data) || OpensAsZip(data) }

func isGzip(data []byte) bool { return len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b }

// isTar reports whether data starts with a tar header: POSIX and GNU name
// themselves with "ustar", and the V7 format, which has no magic, is known
// by the checksum of its header block.
func isTar(data []byte) bool {
	if len(data) >= 262 && string(data[257:262]) == "ustar" {
		return true
	}
	if len(data) < 512 {
		return false
	}
	field := strings.Trim(string(data[148:156]), " \x00")
	want, err := strconv.ParseInt(field, 8, 64)
	if err != nil || field == "" {
		return false
	}
	// The checksum counts its own field as spaces. Old writers summed
	// signed bytes, and archive/tar accepts either sum.
	var unsigned, signed int64
	for i, c := range data[:512] {
		if i >= 148 && i < 156 {
			c = ' '
		}
		unsigned += int64(c)
		signed += int64(int8(c))
	}
	return want == unsigned || want == signed
}

// lfsPointer starts the text Git LFS commits in place of a file it stores.
const lfsPointer = "version https://git-lfs.github.com/spec/v1\n"

// IsLFSPointer reports whether data is a Git LFS pointer, which names a file
// kept outside the repository.
func IsLFSPointer(data []byte) bool { return bytes.HasPrefix(data, []byte(lfsPointer)) }

// ZipLimits bound what WalkArchive reads from one archive, the archives in it
// included. A repository can hold any blob, including one built to expand
// without end.
type ZipLimits struct {
	// Entries is the most entries an archive and the archives in it may list
	// together.
	Entries int
	// EntryBytes is the largest decompressed size of one entry.
	EntryBytes int64
	// TotalBytes is the most that the entries of an archive and of the
	// archives in it may decompress to together. For a tar file it also
	// counts the entries that are not read, because gzip decompresses them
	// to skip them.
	TotalBytes int64
}

// MaxArchiveDepth is how deep WalkArchive opens archives: an archive, and
// the archives in it.
const MaxArchiveDepth = 2

// javaLibDirs hold the dependencies packed into a Java archive.
var javaLibDirs = []string{"BOOT-INF/lib/", "WEB-INF/lib/", "lib/"}

// WalkArchive calls fn for each regular file in the archive data, a zip
// file, a tar file, or a gzip tar file, in archive order, and returns how
// many files it could not read. name is the archive's own name. Content is
// "" for a binary file, so only path rules apply to it, and a UTF-16 file
// with a byte order mark is passed as UTF-8.
//
// An archive in the archive is opened too, and its files are named
// inner!file. A Java archive's dependencies, the archives in its lib
// directories, are not opened: a dependency holds no configuration of the
// application. An archive deeper than MaxArchiveDepth is not opened and
// counts as unread.
//
// A file that is larger than limits.EntryBytes or than what is left of
// limits.TotalBytes, that uses a compression method Go cannot read, or
// whose data is corrupt is not passed to fn and counts as unread, as does
// an archive in the archive that does not open. An error means the archive
// itself did not open, or a zip file lists more than limits.Entries.
func WalkArchive(name string, data []byte, limits ZipLimits, fn func(name, content string)) (unread int, err error) {
	w := &archiveWalker{limits: limits, left: limits.TotalBytes, fn: fn}
	if err := w.walk(name, "", data, 1); err != nil {
		return 0, err
	}
	return w.unread, nil
}

type archiveWalker struct {
	limits  ZipLimits
	left    int64
	entries int
	unread  int
	fn      func(name, content string)
}

func (w *archiveWalker) walk(name, prefix string, data []byte, depth int) error {
	if isGzip(data) || isTar(data) {
		return w.walkTar(name, prefix, data, depth)
	}
	return w.walkZip(name, prefix, data, depth)
}

func (w *archiveWalker) walkZip(name, prefix string, data []byte, depth int) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	// ErrInsecurePath comes with a usable reader. The names are only
	// reported, never written to disk.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return err
	}
	if w.entries+len(zr.File) > w.limits.Entries {
		return fmt.Errorf("%d entries, more than the limit of %d", w.entries+len(zr.File), w.limits.Entries)
	}
	w.entries += len(zr.File)
	for _, f := range zr.File {
		if !f.Mode().IsRegular() || dependency(name, f.Name) {
			continue
		}
		// archive/zip fails a read that passes the size in the header, so
		// the header bounds how much a file can expand.
		if f.UncompressedSize64 > uint64(min(w.limits.EntryBytes, w.left)) {
			w.unread++
			continue
		}
		rc, err := f.Open()
		if err != nil {
			w.unread++
			continue
		}
		// What the entry reads is spent as it reads, so an archive in it
		// has only the rest of the budget.
		ok := w.entry(prefix, f.Name, spendReader{r: rc, left: &w.left}, depth)
		_ = rc.Close()
		if !ok {
			w.unread++
		}
	}
	return nil
}

// errArchiveBudget stops a tar file at limits.TotalBytes.
var errArchiveBudget = errors.New("the archive decompresses to more than the limit")

// budgetReader counts what it reads against left and fails past it.
type budgetReader struct {
	r    io.Reader
	left *int64
}

func (b budgetReader) Read(p []byte) (int, error) {
	if *b.left <= 0 {
		return 0, errArchiveBudget
	}
	p = p[:min(int64(len(p)), *b.left)]
	n, err := b.r.Read(p)
	*b.left -= int64(n)
	return n, err
}

// spendReader counts what it reads against left. The size in a zip header
// bounds the read, so unlike budgetReader it does not stop at the budget.
type spendReader struct {
	r    io.Reader
	left *int64
}

func (s spendReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	*s.left -= int64(n)
	return n, err
}

func (w *archiveWalker) walkTar(name, prefix string, data []byte, depth int) error {
	var r io.Reader = bytes.NewReader(data)
	if isGzip(data) {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return err
		}
		// Close only releases the reader; a corrupt stream already failed a Read.
		defer func() { _ = gz.Close() }()
		r = gz
	}
	tr := tar.NewReader(budgetReader{r: r, left: &w.left})
	for first := true; ; first = false {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if first {
				return err
			}
			// The rest of the archive is corrupt or past the budget.
			w.unread++
			return nil
		}
		if w.entries++; w.entries > w.limits.Entries {
			w.unread++
			return nil
		}
		if !hdr.FileInfo().Mode().IsRegular() || dependency(name, hdr.Name) {
			continue
		}
		if hdr.Size > min(w.limits.EntryBytes, w.left) {
			w.unread++
			continue
		}
		// The budget reader counts what the entry reads.
		if !w.entry(prefix, hdr.Name, tr, depth) {
			w.unread++
		}
	}
}

// dependency reports whether file, in the archive name, is a dependency
// that WalkArchive does not open.
func dependency(name, file string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jar", ".war", ".ear":
	default:
		return false
	}
	return IsArchive(file) && slices.ContainsFunc(javaLibDirs, func(dir string) bool { return strings.HasPrefix(file, dir) })
}

// entry reads the file name of an archive from r and passes it to fn, or
// walks it when it is an archive. It returns false when the file could not
// be read.
func (w *archiveWalker) entry(prefix, name string, r io.Reader, depth int) bool {
	limit := min(w.limits.EntryBytes, w.left)
	lr := &io.LimitedReader{R: r, N: limit + 1}
	if IsArchive(name) {
		if depth >= MaxArchiveDepth {
			return false
		}
		data, err := io.ReadAll(lr)
		if err != nil || int64(len(data)) > limit {
			return false
		}
		if !OpensAsArchive(data) {
			w.fn(prefix+name, entryText(data))
			return true
		}
		if err := w.walk(name, prefix+name+ArchiveSeparator, data, depth+1); err != nil {
			return false
		}
		return true
	}
	head := make([]byte, BinarySniff)
	n, err := io.ReadFull(lr, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false
	}
	head = head[:n]
	if _, utf16Text := DecodeUTF16(head); LooksBinary(head) && !utf16Text {
		w.fn(prefix+name, "")
		return true
	}
	rest, err := io.ReadAll(lr)
	used := int64(n + len(rest))
	if err != nil || used > limit {
		return false
	}
	w.fn(prefix+name, entryText(append(head, rest...)))
	return true
}

// entryText returns the text of a file: UTF-8, UTF-16 with a byte order
// mark decoded, or "" for a binary file.
func entryText(data []byte) string {
	if s, ok := DecodeUTF16(data); ok {
		return s
	}
	if LooksBinary(data) {
		return ""
	}
	return string(data)
}
