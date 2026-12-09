package workspace

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A tar that breaks off is an error of the snapshot, and so is a file the blob store cannot keep; neither is a snapshot that is
// too large.
func TestIngestFailsOnABrokenArchiveOrABlobStoreThatCannotKeepAFile(t *testing.T) {
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	if err := writer.WriteHeader(&tar.Header{Name: "main.c", Typeflag: tar.TypeReg, Mode: 0o644, Size: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(bytes.Repeat([]byte("x"), 100)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	blobs, err := NewBlobs(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewSnapshots(nil, blobs, nil, DefaultSnapshotLimits(), time.Now)
	// A block of text where a header should be fails its checksum.
	if _, _, _, err := s.ingest(bytes.NewReader(bytes.Repeat([]byte("x"), 1024))); err == nil || !strings.Contains(err.Error(), "reading the archive of /work") {
		t.Errorf("a broken archive: %v", err)
	}
	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s = NewSnapshots(nil, Blobs{dir: file}, nil, DefaultSnapshotLimits(), time.Now)
	if _, _, _, err := s.ingest(bytes.NewReader(archive.Bytes())); err == nil || errors.Is(err, ErrSnapshotTooLarge) {
		t.Errorf("a blob store that cannot keep a file: %v", err)
	}
}
