package runner

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// sanitizeInput writes the headers as a tar, each regular file with as many bytes as its size.
func sanitizeInput(t *testing.T, headers ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, h := range headers {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = w.Write(bytes.Repeat([]byte("x"), int(h.Size)))
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var testLimits = sanitizeLimits{bytes: 1 << 20, files: 10, what: "test bundle"}

// What a bundle keeps is rewritten as the student's: folders 0755, files 0644 or 0755 when they could be run, links as they are,
// times to the second, owner 1000.
func TestSanitizeRewritesWhatItKeeps(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 30, 15, 987654321, time.FixedZone("UTC-6", -6*3600))
	input := sanitizeInput(t,
		&tar.Header{Name: "src/", Typeflag: tar.TypeDir, Mode: 0o700, ModTime: when, Format: tar.FormatPAX},
		&tar.Header{Name: "src/run.sh", Typeflag: tar.TypeReg, Mode: 0o700, Size: 3, ModTime: when, Format: tar.FormatPAX},
		&tar.Header{Name: "src/notes.txt", Typeflag: tar.TypeReg, Mode: 0o600, Size: 2, ModTime: when, Format: tar.FormatPAX},
		&tar.Header{Name: "src/latest", Typeflag: tar.TypeSymlink, Linkname: "notes.txt", ModTime: when, Format: tar.FormatPAX},
	)
	var out bytes.Buffer
	files, skipped, err := sanitize(bytes.NewReader(input), &out, testLimits, false)
	if err != nil || files != 3 || len(skipped) != 0 {
		t.Fatalf("files %d, skipped %v, err %v", files, skipped, err)
	}
	want := []string{"src/ dir 0755 0 ", "src/run.sh file 0755 3 ", "src/notes.txt file 0644 2 ", "src/latest link 0777 0 notes.txt"}
	kinds := map[byte]string{tar.TypeDir: "dir", tar.TypeReg: "file", tar.TypeSymlink: "link"}
	var got []string
	reader := tar.NewReader(&out)
	for {
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s %s %04o %d %s", h.Name, kinds[h.Typeflag], h.Mode, h.Size, h.Linkname))
		if h.Uid != StudentUID || h.Gid != StudentGID || !h.ModTime.Equal(when.Truncate(time.Second)) {
			t.Errorf("%s: owner %d:%d, time %v", h.Name, h.Uid, h.Gid, h.ModTime)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("kept:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A lenient pass leaves out, and names, what it cannot give a container, up to maxSkippedNames names; what it keeps goes through.
func TestALenientPassNamesWhatItLeavesOut(t *testing.T) {
	headers := []*tar.Header{
		{Name: "pipe", Typeflag: tar.TypeFifo},
		{Name: "device", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3},
		{Name: "out", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "kept.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1},
	}
	for i := range maxSkippedNames {
		headers = append(headers, &tar.Header{Name: fmt.Sprintf("bad\\%02d", i), Typeflag: tar.TypeReg, Mode: 0o644, Size: 1})
	}
	files, skipped, err := sanitize(bytes.NewReader(sanitizeInput(t, headers...)), io.Discard, testLimits, true)
	if err != nil || files != 1 {
		t.Fatalf("files %d, err %v", files, err)
	}
	if len(skipped) != maxSkippedNames || strings.Join(skipped[:4], ",") != `pipe,device,out,bad\00` {
		t.Errorf("skipped %d: %v", len(skipped), skipped)
	}
}

var errFull = errors.New("the disk is full")

type fullWriter struct{}

func (fullWriter) Write([]byte) (int, error) { return 0, errFull }

// A bundle that ends in the middle of a file is refused, and a copy that cannot be written fails with the writer's error.
func TestSanitizeFailsOnACutFileOrAWriterThatFails(t *testing.T) {
	var cut bytes.Buffer
	w := tar.NewWriter(&cut)
	if err := w.WriteHeader(&tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 100}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(bytes.Repeat([]byte("x"), 10))
	if _, _, err := sanitize(&cut, io.Discard, testLimits, false); !errors.Is(err, ErrBadRequest) || !strings.Contains(err.Error(), "a.txt: the test bundle ends in the middle of a file") {
		t.Errorf("a cut file: %v", err)
	}
	whole := sanitizeInput(t, &tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1})
	if _, _, err := sanitize(bytes.NewReader(whole), fullWriter{}, testLimits, false); !errors.Is(err, errFull) {
		t.Errorf("a writer that fails: %v", err)
	}
}
