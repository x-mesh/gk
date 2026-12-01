package secrets

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type zipFile struct {
	name   string
	data   string
	method uint16
}

func buildZip(t *testing.T, files ...zipFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		if f.method == 0 {
			f.method = zip.Deflate
		}
		h := &zip.FileHeader{Name: f.name, Method: f.method}
		if strings.HasSuffix(f.name, "/") {
			h.Method = zip.Store
		}
		create := zw.CreateHeader
		if h.Method != zip.Store && h.Method != zip.Deflate {
			// The writer has no compressor for the method, so the data is
			// written as if already compressed.
			h.CompressedSize64, h.UncompressedSize64 = uint64(len(f.data)), uint64(len(f.data))
			create = zw.CreateRaw
		}
		w, err := create(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIsArchive(t *testing.T) {
	for p, want := range map[string]bool{
		"was/app-1.0.jar": true, "APP.WAR": true, "x.ear": true, "dist/site.zip": true,
		"a.tar.gz": true, "B.TGZ": true, "c.tar": true, "lib.aar": true, "app.apk": true,
		"pkg-1.0-py3-none-any.whl": true, "Pkg.1.0.nupkg": true,
		"app.jar.sha1": false, "jar": false, ".tgz": false, "data.json.gz": false, "a.gz": false,
	} {
		if got := IsArchive(p); got != want {
			t.Errorf("IsArchive(%q) = %v, want %v", p, got, want)
		}
	}
}

// A zip file with a name that leaves the archive still opens: the names are
// only reported, never written to disk. Go returns ErrInsecurePath for such
// a name only when GODEBUG has zipinsecurepath=0.
func TestOpensAsZip(t *testing.T) {
	t.Setenv("GODEBUG", "zipinsecurepath=0")
	insecure := buildZip(t, zipFile{name: "../escape.yml", data: "a: 1\n"})
	if _, err := zip.NewReader(bytes.NewReader(insecure), int64(len(insecure))); !errors.Is(err, zip.ErrInsecurePath) {
		t.Fatalf("zip.NewReader error = %v, want ErrInsecurePath", err)
	}
	plain := buildZip(t, zipFile{name: "app.yml", data: "a: 1\n"})
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"zip":           {plain, true},
		"insecure name": {insecure, true},
		"launch script": {append([]byte("#!/bin/sh\nexec java -jar \"$0\"\n"), plain...), true},
		"text":          {[]byte("password: x\n"), false},
		"text with PK":  {[]byte("PK password: x\n"), false},
		"empty":         {nil, false},
	} {
		if got := OpensAsZip(c.data); got != c.want {
			t.Errorf("%s: OpensAsZip = %v, want %v", name, got, c.want)
		}
	}
}

func TestWalkArchive_PassesTextAndBinaryFilesAndCountsUnread(t *testing.T) {
	data := buildZip(t,
		zipFile{name: "BOOT-INF/"},
		zipFile{name: "BOOT-INF/classes/application.yml", data: "a: 1\nb: 2\n"},
		zipFile{name: "BOOT-INF/classes/App.class", data: "\xca\xfe\xba\xbe\x00\x00"},
		zipFile{name: "big.txt", data: strings.Repeat("x", 65)},
		zipFile{name: "odd.txt", data: "z", method: 99},
		zipFile{name: "empty.txt"},
	)
	var got []string
	unread, err := WalkArchive("a.zip", data, ZipLimits{Entries: 10, EntryBytes: 64, TotalBytes: 1 << 20}, func(name, content string) {
		got = append(got, name+"="+content)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"BOOT-INF/classes/application.yml=a: 1\nb: 2\n", "BOOT-INF/classes/App.class=", "empty.txt="}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("files = %q, want %q", got, want)
	}
	// big.txt is over the entry limit and odd.txt uses an unknown method.
	if unread != 2 {
		t.Errorf("unread = %d, want 2", unread)
	}
}

// A text file longer than the binary sniff must arrive whole.
func TestWalkArchive_LongTextFileIsWhole(t *testing.T) {
	text := strings.Repeat("key: value\n", 2000)
	data := buildZip(t, zipFile{name: "a.yml", data: text})
	var got string
	if _, err := WalkArchive("a.zip", data, ZipLimits{Entries: 1, EntryBytes: 1 << 20, TotalBytes: 1 << 20}, func(_, content string) { got = content }); err != nil {
		t.Fatal(err)
	}
	if got != text {
		t.Errorf("got %d bytes, want %d", len(got), len(text))
	}
}

func TestWalkArchive_Rejects(t *testing.T) {
	two := buildZip(t, zipFile{name: "a"}, zipFile{name: "b"})
	cases := map[string][]byte{
		"not a zip":          []byte("plain text named .jar"),
		"truncated":          two[:len(two)-10],
		"too many entries":   two,
		"empty blob":         nil,
		"zip header only":    []byte("PK\x03\x04"),
		"directory past end": append([]byte(nil), two[:len(two)/2]...),
	}
	for name, data := range cases {
		called := false
		if _, err := WalkArchive("a.zip", data, ZipLimits{Entries: 1, EntryBytes: 64, TotalBytes: 1 << 20}, func(string, string) { called = true }); err == nil || called {
			t.Errorf("%s: err=%v called=%v, want an error before any file", name, err, called)
		}
	}
}

// Files that fit the entry limit can still add up without end, so the files
// of one archive share a budget. A file that does not fit what is left is
// not read, and a smaller one after it still is.
func TestWalkArchive_FilesShareTheTotalBudget(t *testing.T) {
	data := buildZip(t,
		zipFile{name: "a.txt", data: strings.Repeat("a", 80)},
		zipFile{name: "b.txt", data: strings.Repeat("b", 80)},
		zipFile{name: "c.txt", data: strings.Repeat("c", 30)},
	)
	var got []string
	unread, err := WalkArchive("a.zip", data, ZipLimits{Entries: 10, EntryBytes: 100, TotalBytes: 150}, func(name, _ string) {
		got = append(got, name)
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "a.txt,c.txt" || unread != 1 {
		t.Errorf("read %v with %d unread, want a.txt,c.txt with 1 unread", got, unread)
	}
}

// utf16Bytes encodes s as UTF-16 with a byte order mark.
func utf16Bytes(s string, bigEndian bool) []byte {
	out := []byte{0xFF, 0xFE}
	if bigEndian {
		out = []byte{0xFE, 0xFF}
	}
	for _, r := range s {
		u := uint16(r)
		if bigEndian {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	return out
}

func TestDecodeUTF16(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want string
		ok   bool
	}{
		"little endian":        {utf16Bytes("$t = 'x'\r\n", false), "$t = 'x'\r\n", true},
		"big endian":           {utf16Bytes("a=1", true), "a=1", true},
		"no byte order mark":   {utf16Bytes("a=1", false)[2:], "", false},
		"odd length":           {append(utf16Bytes("a", false), 'b'), "a�", true},
		"unpaired surrogate":   {[]byte{0xFF, 0xFE, 0x00, 0xD8, 'a', 0}, "�a", true},
		"byte order mark only": {[]byte{0xFF, 0xFE}, "", true},
		"one byte":             {[]byte{0xFF}, "", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := DecodeUTF16(c.data)
			if got != c.want || ok != c.ok {
				t.Errorf("DecodeUTF16 = %q, %v; want %q, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// A UTF-16 file in an archive is text: git's binary test would drop it.
func TestWalkArchive_UTF16FileIsText(t *testing.T) {
	data := buildZip(t, zipFile{name: "conf/app.ps1", data: string(utf16Bytes("$t = 'v'\r\n", false)), method: zip.Deflate})
	var got string
	if _, err := WalkArchive("a.zip", data, ZipLimits{Entries: 10, EntryBytes: 1 << 20, TotalBytes: 1 << 20}, func(_, content string) { got = content }); err != nil {
		t.Fatal(err)
	}
	if got != "$t = 'v'\r\n" {
		t.Errorf("content = %q", got)
	}
}

type tarFile struct {
	name, data string
	link       bool
}

func buildTar(t *testing.T, gz bool, files ...tarFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	var w io.Writer = &buf
	var zw *gzip.Writer
	if gz {
		zw = gzip.NewWriter(&buf)
		w = zw
	}
	tw := tar.NewWriter(w)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.data)), Typeflag: tar.TypeReg}
		switch {
		case f.link:
			h = &tar.Header{Name: f.name, Linkname: "target", Typeflag: tar.TypeSymlink}
		case strings.HasSuffix(f.name, "/"):
			h = &tar.Header{Name: f.name, Mode: 0o755, Typeflag: tar.TypeDir}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(f.data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if zw != nil {
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func walkAll(t *testing.T, name string, data []byte, limits ZipLimits) ([]string, int, error) {
	t.Helper()
	var got []string
	unread, err := WalkArchive(name, data, limits, func(file, content string) {
		got = append(got, file+"="+content)
	})
	return got, unread, err
}

var roomy = ZipLimits{Entries: 100, EntryBytes: 1 << 20, TotalBytes: 1 << 22}

func TestWalkArchive_TarFiles(t *testing.T) {
	files := []tarFile{{name: "config/app.properties", data: "k=v\n"}, {name: "config/"}, {name: "bin/run", link: true}}
	for name, gz := range map[string]bool{"a.tar": false, "a.tar.gz": true, "a.tgz": true} {
		t.Run(name, func(t *testing.T) {
			got, unread, err := walkAll(t, name, buildTar(t, gz, files...), roomy)
			if err != nil || unread != 0 || strings.Join(got, "|") != "config/app.properties=k=v\n" {
				t.Errorf("files = %q, unread %d, err %v", got, unread, err)
			}
		})
	}
}

func TestWalkArchive_NestedArchives(t *testing.T) {
	war := buildZip(t, zipFile{name: "WEB-INF/classes/app.properties", data: "k=v\n"}, zipFile{name: "WEB-INF/lib/dep.jar", data: string(buildZip(t, zipFile{name: "dep.properties", data: "d=1\n"}))})
	ear := buildZip(t, zipFile{name: "web.war", data: string(war)})
	deep := buildZip(t, zipFile{name: "a.zip", data: string(buildZip(t, zipFile{name: "b.zip", data: string(buildZip(t, zipFile{name: "c.txt", data: "c\n"}))}))})
	appJar := buildZip(t, zipFile{name: "application.yml", data: "a: 1\n"})
	dist := buildTar(t, true, tarFile{name: "lib/app.jar", data: string(appJar)})
	inZip := buildZip(t, zipFile{name: "conf.tar.gz", data: string(buildTar(t, true, tarFile{name: "x.env", data: "x=1\n"}))})
	bootJar := buildZip(t, zipFile{name: "BOOT-INF/lib/dep.jar", data: string(appJar)}, zipFile{name: "BOOT-INF/classes/a.yml", data: "b: 2\n"})
	cases := map[string]struct {
		name   string
		data   []byte
		want   string
		unread int
	}{
		"war in an ear, its dependency left alone": {"app.ear", ear, "web.war!WEB-INF/classes/app.properties=k=v\n", 0},
		"third level not opened":                   {"top.zip", deep, "", 1},
		"jar in the lib of a tarball":              {"dist.tar.gz", dist, "lib/app.jar!application.yml=a: 1\n", 0},
		"tar.gz in a zip":                          {"bundle.zip", inZip, "conf.tar.gz!x.env=x=1\n", 0},
		"dependency of a Spring Boot jar":          {"app.jar", bootJar, "BOOT-INF/classes/a.yml=b: 2\n", 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, unread, err := walkAll(t, c.name, c.data, roomy)
			if err != nil || unread != c.unread || strings.Join(got, "|") != c.want {
				t.Errorf("files = %q, unread %d, err %v; want %q, unread %d", got, unread, err, c.want, c.unread)
			}
		})
	}
}

func TestWalkArchive_TarLimits(t *testing.T) {
	t.Run("corrupt gzip", func(t *testing.T) {
		if _, _, err := walkAll(t, "a.tgz", []byte{0x1f, 0x8b, 0x00, 0x01, 0x02}, roomy); err == nil {
			t.Error("want an error for a corrupt gzip stream")
		}
	})
	t.Run("gzip that is not a tar file", func(t *testing.T) {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(strings.Repeat("not a tar header ", 100)))
		_ = zw.Close()
		if _, _, err := walkAll(t, "a.tgz", buf.Bytes(), roomy); err == nil {
			t.Error("want an error for gzip data that holds no tar file")
		}
	})
	t.Run("expands past the total", func(t *testing.T) {
		big := strings.Repeat("0", 1<<16)
		data := buildTar(t, true, tarFile{name: "a.txt", data: "a\n"}, tarFile{name: "zeros.txt", data: big}, tarFile{name: "z.txt", data: "z\n"})
		got, unread, err := walkAll(t, "a.tgz", data, ZipLimits{Entries: 100, EntryBytes: 1 << 20, TotalBytes: 1 << 14})
		if err != nil || unread == 0 || strings.Join(got, "|") != "a.txt=a\n" {
			t.Errorf("files = %q, unread %d, err %v; want only a.txt and an unread count", got, unread, err)
		}
	})
	t.Run("more entries than the limit", func(t *testing.T) {
		data := buildTar(t, false, tarFile{name: "a.txt", data: "a\n"}, tarFile{name: "b.txt", data: "b\n"}, tarFile{name: "c.txt", data: "c\n"})
		got, unread, err := walkAll(t, "a.tar", data, ZipLimits{Entries: 2, EntryBytes: 1 << 20, TotalBytes: 1 << 20})
		if err != nil || unread != 1 || strings.Join(got, "|") != "a.txt=a\n|b.txt=b\n" {
			t.Errorf("files = %q, unread %d, err %v; want a.txt and b.txt, and the rest unread", got, unread, err)
		}
	})
	t.Run("entry over the limit", func(t *testing.T) {
		data := buildTar(t, false, tarFile{name: "big.txt", data: strings.Repeat("x", 100)}, tarFile{name: "ok.txt", data: "ok\n"})
		got, unread, err := walkAll(t, "a.tar", data, ZipLimits{Entries: 100, EntryBytes: 64, TotalBytes: 1 << 20})
		if err != nil || unread != 1 || strings.Join(got, "|") != "ok.txt=ok\n" {
			t.Errorf("files = %q, unread %d, err %v", got, unread, err)
		}
	})
}

// An archive in a zip file has only what is left of the total once the
// archive itself is read: the two reads together are within the limit.
func TestWalkArchive_NestedZipSharesTheTotal(t *testing.T) {
	inner := buildZip(t, zipFile{name: "app.properties", data: strings.Repeat("k=v\n", 25), method: zip.Store})
	outer := buildZip(t, zipFile{name: "inner.zip", data: string(inner), method: zip.Store})
	limits := ZipLimits{Entries: 100, EntryBytes: 1 << 20, TotalBytes: int64(len(inner)) + 50}
	got, unread, err := walkAll(t, "outer.zip", outer, limits)
	if err != nil || unread != 1 || len(got) != 0 {
		t.Errorf("files = %q, unread %d, err %v; want the inner file unread", got, unread, err)
	}
	limits.TotalBytes = int64(len(inner)) + 100
	if got, unread, err = walkAll(t, "outer.zip", outer, limits); err != nil || unread != 0 || len(got) != 1 {
		t.Errorf("files = %q, unread %d, err %v; want the inner file read", got, unread, err)
	}
}

// A V7 tar file has no "ustar" magic; its header checksum makes it a tar file.
func TestWalkArchive_V7Tar(t *testing.T) {
	// A name with a byte of 0x80 and up makes the signed and the unsigned
	// sum differ; old writers wrote the signed one.
	for _, c := range []struct {
		name   string
		signed bool
	}{{"app.properties", false}, {"caf\xe9.properties", false}, {"caf\xe9.properties", true}} {
		// archive/tar writes a name that is not ASCII in a PAX header, so the
		// byte goes into the V7 header by hand.
		data := buildTar(t, false, tarFile{name: strings.ReplaceAll(c.name, "\xe9", "e"), data: "k=v\n"})
		copy(data, c.name)
		// Clear the magic and the version, and write the checksum again.
		for i := 257; i < 265; i++ {
			data[i] = 0
		}
		for i := 148; i < 156; i++ {
			data[i] = ' '
		}
		var unsigned, signed int64
		for _, b := range data[:512] {
			unsigned += int64(b)
			signed += int64(int8(b))
		}
		sum := unsigned
		if c.signed {
			sum = signed
		}
		if c.name != "app.properties" && signed == unsigned {
			t.Fatalf("premise broken: %q gives one sum", c.name)
		}
		copy(data[148:], fmt.Sprintf("%06o\x00 ", sum))
		if _, err := tar.NewReader(bytes.NewReader(data)).Next(); err != nil {
			t.Fatalf("premise broken: archive/tar does not read the V7 header of %q (signed %v): %v", c.name, c.signed, err)
		}
		got, unread, err := walkAll(t, "a.tar", data, roomy)
		if err != nil || unread != 0 || strings.Join(got, "|") != c.name+"=k=v\n" {
			t.Errorf("%q (signed %v): files = %q, unread %d, err %v", c.name, c.signed, got, unread, err)
		}
	}
	if OpensAsArchive([]byte(strings.Repeat("password: x\n", 64))) {
		t.Error("text of 512 bytes and more opens as an archive")
	}
}

func TestOpensAsArchive(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"zip":    {buildZip(t, zipFile{name: "a", data: "b"}), true},
		"tar":    {buildTar(t, false, tarFile{name: "a", data: "b"}), true},
		"tar.gz": {buildTar(t, true, tarFile{name: "a", data: "b"}), true},
		"text":   {[]byte("password: x\n"), false},
	} {
		if got := OpensAsArchive(c.data); got != c.want {
			t.Errorf("%s: OpensAsArchive = %v, want %v", name, got, c.want)
		}
	}
}
