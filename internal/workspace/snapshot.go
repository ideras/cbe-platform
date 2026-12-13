package workspace

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// SnapshotLimits bound what a snapshot may hold, whatever a student has made: the volume has its own quota, and these keep the exam
// server's disk and memory safe if the quota is raised.
type SnapshotLimits struct {
	MaxFiles int
	MaxBytes int64
	// MaxFileBytes is the largest single file.
	MaxFileBytes int64
}

// DefaultSnapshotLimits are above the largest /work the runner allows (500 MiB, 20,000 files).
func DefaultSnapshotLimits() SnapshotLimits {
	return SnapshotLimits{MaxFiles: 50_000, MaxBytes: 600 << 20, MaxFileBytes: 500 << 20}
}

// ErrSnapshotTooLarge means a student's files went over the snapshot limits.
var ErrSnapshotTooLarge = errors.New("workspace: the student's files are too large to snapshot")

// Entry is one path of a snapshot.
type Entry struct {
	Path string `json:"path"`
	// Type is "file", "dir" or "link".
	Type string `json:"type"`
	Mode int64  `json:"mode"`
	Size int64  `json:"size,omitempty"`
	// Hash names the content of a file in the blob store.
	Hash string `json:"hash,omitempty"`
	// Link is where a symbolic link points. It is only ever data: nothing follows it.
	Link string `json:"link,omitempty"`
}

// Manifest lists everything in a snapshot, sorted by path. Its hash identifies the snapshot's content.
type Manifest struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Runner is what snapshots need of the runner: a tar stream of a path under /work (the archive endpoint, decision D14).
type Runner interface {
	Archive(ctx context.Context, session, path string) (io.ReadCloser, error)
}

// Snapshots takes and restores snapshots of a student's /work.
type Snapshots struct {
	repo   Repository
	blobs  Blobs
	runner Runner
	limits SnapshotLimits
	now    func() time.Time
}

// NewSnapshots makes the snapshot store over a blob store.
func NewSnapshots(repo Repository, blobs Blobs, runner Runner, limits SnapshotLimits, now func() time.Time) *Snapshots {
	return &Snapshots{repo: repo, blobs: blobs, runner: runner, limits: limits, now: now}
}

// safeName cleans a name from the tar of a student's files, which are theirs to name as they like: it returns the name as a
// slash-separated relative path, or "" when the entry is the folder itself or the name is one no snapshot can carry.
func safeName(name string) (string, bool) {
	name = strings.TrimPrefix(name, "./")
	name = strings.TrimSuffix(name, "/")
	if name == "" || name == "." {
		return "", true
	}
	if len(name) > 4096 || strings.HasPrefix(name, "/") || !utf8.ValidString(name) {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || len(part) > 255 {
			return "", false
		}
		for _, r := range part {
			if r < ' ' || r == 0x7f || r == '\\' {
				return "", false
			}
		}
	}
	return name, true
}

func validLink(target string) bool {
	return target != "" && len(target) <= 4096 && utf8.ValidString(target) && !strings.ContainsRune(target, 0)
}

// Take reads /work through the archive endpoint and records a snapshot for the reason. A periodic snapshot of files that have not
// changed since the last one adds nothing (the last one is touched); the other reasons always leave a row, because they say why.
// created says whether a new row was made.
func (s *Snapshots) Take(ctx context.Context, session, reason string) (record SnapshotRecord, created bool, err error) {
	record, _, created, err = s.TakeManifest(ctx, session, reason)
	return record, created, err
}

// TakeManifest is Take, and gives the manifest too, for what is made of the snapshot at once (a submission).
func (s *Snapshots) TakeManifest(ctx context.Context, session, reason string) (record SnapshotRecord, manifest Manifest, created bool, err error) {
	defer s.blobs.Keep()()
	stream, err := s.runner.Archive(ctx, session, "/work/.")
	if err != nil {
		return SnapshotRecord{}, Manifest{}, false, err
	}
	defer stream.Close()
	manifest, bytes, skipped, err := s.ingest(stream)
	if err != nil {
		return SnapshotRecord{}, Manifest{}, false, err
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return SnapshotRecord{}, Manifest{}, false, err
	}
	hash, err := s.blobs.PutBytes(encoded)
	if err != nil {
		return SnapshotRecord{}, Manifest{}, false, err
	}
	now := s.now().UTC()
	if reason == ReasonPeriodic {
		if latest, err := s.repo.LatestSnapshot(ctx, session); err == nil && latest.ManifestHash == hash {
			return latest, manifest, false, s.repo.TouchSnapshot(ctx, session, now)
		}
	}
	files := 0
	for _, e := range manifest.Entries {
		if e.Type != "dir" {
			files++
		}
	}
	record = SnapshotRecord{SessionID: session, Reason: reason, TakenAt: now, ManifestHash: hash, Files: files, Bytes: bytes, Skipped: skipped}
	if record.ID, err = s.repo.RecordSnapshot(ctx, record); err != nil {
		return SnapshotRecord{}, Manifest{}, false, err
	}
	return record, manifest, true, nil
}

// ingest reads the tar of a student's files into the blob store and returns the manifest. The tar comes from a filesystem the student
// controls: a name that is unsafe, a type that is not a file, a folder or a link, and a hard link whose target is not in the archive
// are left out and counted, never followed and never an error.
func (s *Snapshots) ingest(r io.Reader) (Manifest, int64, int, error) {
	in := &ingestion{s: s, reader: tar.NewReader(r), byPath: map[string]Entry{}}
	for {
		header, err := in.reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, 0, 0, fmt.Errorf("reading the archive of /work: %w", err)
		}
		name, ok := safeName(header.Name)
		if !ok {
			in.skipped++
			continue
		}
		if name == "" {
			continue
		}
		if len(in.byPath) >= s.limits.MaxFiles {
			return Manifest{}, 0, 0, ErrSnapshotTooLarge
		}
		entry, keep, err := in.entry(header, name)
		if err != nil {
			return Manifest{}, 0, 0, err
		}
		if !keep {
			in.skipped++
			continue
		}
		in.byPath[name] = entry
	}
	manifest := Manifest{Version: 1, Entries: make([]Entry, 0, len(in.byPath))}
	for _, e := range in.byPath {
		manifest.Entries = append(manifest.Entries, e)
	}
	sort.Slice(manifest.Entries, func(i, j int) bool { return manifest.Entries[i].Path < manifest.Entries[j].Path })
	return manifest, in.total, in.skipped, nil
}

// ingestion is one ingest: the entries read so far by path, the bytes of their files, and how many entries were left out.
type ingestion struct {
	s       *Snapshots
	reader  *tar.Reader
	byPath  map[string]Entry
	total   int64
	skipped int
}

// entry is the manifest entry of one header of the tar. keep is false for an entry the snapshot leaves out: a link that is not
// valid, a hard link to no file of the archive, and a type that is not a file, a folder or a link.
func (in *ingestion) entry(header *tar.Header, name string) (entry Entry, keep bool, err error) {
	entry = Entry{Path: name, Mode: header.Mode & 0o777}
	switch header.Typeflag {
	case tar.TypeDir:
		entry.Type = "dir"
	case tar.TypeReg:
		return in.file(entry, header.Size)
	case tar.TypeSymlink:
		if !validLink(header.Linkname) {
			return Entry{}, false, nil
		}
		entry.Type, entry.Link = "link", header.Linkname
	case tar.TypeLink:
		// The first name of an inode is a file in the archive and the others are links to it: the content is the same.
		target, found := safeName(header.Linkname)
		prior, known := in.byPath[target]
		if !found || !known || prior.Type != "file" {
			return Entry{}, false, nil
		}
		entry.Type, entry.Size, entry.Hash = "file", prior.Size, prior.Hash
		in.total += prior.Size
	default:
		return Entry{}, false, nil
	}
	return entry, true, nil
}

// file keeps the content of a file in the blob store. A file over the limits, alone or with the files before it, makes the
// snapshot too large.
func (in *ingestion) file(entry Entry, size int64) (Entry, bool, error) {
	limits := in.s.limits
	if size > limits.MaxFileBytes || in.total+size > limits.MaxBytes {
		return Entry{}, false, ErrSnapshotTooLarge
	}
	hash, stored, err := in.s.blobs.Put(in.reader, limits.MaxFileBytes)
	if err != nil {
		if errors.Is(err, ErrTooLarge) {
			return Entry{}, false, ErrSnapshotTooLarge
		}
		return Entry{}, false, err
	}
	in.total += stored
	entry.Type, entry.Size, entry.Hash = "file", stored, hash
	return entry, true, nil
}

// Manifest reads the manifest of a snapshot.
func (s *Snapshots) Manifest(ctx context.Context, id int64) (SnapshotRecord, Manifest, error) {
	record, err := s.repo.Snapshot(ctx, id)
	if err != nil {
		return SnapshotRecord{}, Manifest{}, err
	}
	if record.ManifestHash == "" {
		return record, Manifest{}, ErrErased
	}
	data, err := s.blobs.Read(record.ManifestHash, 64<<20)
	if err != nil {
		return record, Manifest{}, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != record.ManifestHash {
		return record, Manifest{}, fmt.Errorf("workspace: the manifest of snapshot %d does not match its hash", id)
	}
	var manifest Manifest
	return record, manifest, json.Unmarshal(data, &manifest)
}

// WriteTar writes a snapshot as a tar archive, deterministically: the same snapshot is always the same bytes. Files are owned by
// root here; whoever extracts them decides the owner. Links are written as links and are never followed.
func (s *Snapshots) WriteTar(ctx context.Context, id int64, w io.Writer) error {
	record, manifest, err := s.Manifest(ctx, id)
	if err != nil {
		return err
	}
	return s.writeManifestTar(w, manifest, record.TakenAt, fmt.Sprintf("snapshot %d", id))
}

// writeManifestTar writes the entries of a manifest, a snapshot's or a submission's, as a tar archive.
func (s *Snapshots) writeManifestTar(w io.Writer, manifest Manifest, at time.Time, what string) error {
	out := tar.NewWriter(w)
	for _, e := range manifest.Entries {
		header := &tar.Header{Name: e.Path, Mode: e.Mode, ModTime: at.Truncate(time.Second), Format: tar.FormatPAX}
		switch e.Type {
		case "dir":
			header.Typeflag, header.Name = tar.TypeDir, e.Path+"/"
		case "link":
			header.Typeflag, header.Linkname, header.Mode = tar.TypeSymlink, e.Link, 0o777
		default:
			header.Typeflag, header.Size = tar.TypeReg, e.Size
		}
		if err := out.WriteHeader(header); err != nil {
			return err
		}
		if e.Type == "file" {
			f, err := s.blobs.Open(e.Hash)
			if err != nil {
				return fmt.Errorf("%s: %s: %w", what, e.Path, err)
			}
			_, err = io.Copy(out, f)
			f.Close()
			if err != nil {
				return err
			}
		}
	}
	return out.Close()
}
