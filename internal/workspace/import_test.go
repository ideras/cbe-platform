package workspace

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"exam-platform/internal/runner"
	"exam-platform/shared/calc"
)

// importRepo keeps the exams an import stores; nothing else of the repository is used.
type importRepo struct {
	Repository
	created []ExamRecord
	fail    error
}

func (r *importRepo) CreateExam(_ context.Context, exam ExamRecord) error {
	if r.fail != nil {
		return r.fail
	}
	r.created = append(r.created, exam)
	return nil
}

// importRunner answers that every course image is approved and present.
type importRunner struct{ asked []string }

func (r *importRunner) ImageInspect(_ context.Context, name string) (runner.ImageStatus, error) {
	r.asked = append(r.asked, name)
	return runner.ImageStatus{Name: name, Approved: true, Present: true}, nil
}

// bundleOf makes a bundle of files, in name order.
func bundleOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, name := range names {
		mode := int64(0o644)
		if name == "grade" {
			mode = 0o755
		}
		if err := writer.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func bundleHash(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// importFixture is an importer over fakes, with a valid package: its document, its starter bundle and its grading bundle.
type importFixture struct {
	importer         *Importer
	repo             *importRepo
	runner           *importRunner
	graceAsked       int
	doc              Document
	starter, grading []byte
}

func newImportFixture(t *testing.T) *importFixture {
	t.Helper()
	blobs, err := NewBlobs(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	f := &importFixture{repo: &importRepo{}, runner: &importRunner{}}
	f.starter = bundleOf(t, map[string]string{"Makefile": "all:\n\techo built\n", "src/main.c": "int main(void) { return 0; }\n"})
	f.grading = bundleOf(t, map[string]string{"grade": "#!/bin/sh\necho '{}'\n"})
	f.importer = &Importer{Repo: f.repo, Runner: f.runner, Blobs: blobs, Max: Resources{CPU: 2, MemoryMB: 2048, DiskMB: 500},
		DefaultGrace: func(context.Context) (int64, error) { f.graceAsked++; return 45, nil },
		Now:          func() time.Time { return time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) }}
	grace := int64(120)
	f.doc = Document{Kind: "workspace", Title: "Lab 1", PIN: "exam-secret", DurationSeconds: 3600, GraceSeconds: &grace,
		Workspace:     Settings{Image: "cbe/cpp20", Terminal: true, Run: "make run", Check: "make check", Resources: Resources{CPU: 1, MemoryMB: 256, DiskMB: 50}},
		Content:       Content{Instructions: "<p>Build it.</p>", Todos: []Todo{{ID: "t1", TextHTML: "Do one"}}},
		StarterBundle: bundleHash(f.starter), GradingBundle: bundleHash(f.grading)}
	return f
}

func (f *importFixture) importDoc(t *testing.T, doc Document) (string, error) {
	t.Helper()
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return f.importer.Import(context.Background(), "class-1", encoded, f.starter, f.grading, nil)
}

func problemsOf(t *testing.T, err error) []string {
	t.Helper()
	var problems *ValidationError
	if !errors.As(err, &problems) {
		t.Fatalf("not a validation error: %v", err)
	}
	return problems.Problems
}

// A document that is empty, too large, not JSON of a document, or followed by more JSON is refused with that one problem.
func TestImportRefusesADocumentItCannotRead(t *testing.T) {
	f := newImportFixture(t)
	cases := map[string]struct {
		document []byte
		says     string
	}{
		"empty":         {nil, "the document must be 1 to"},
		"too large":     {bytes.Repeat([]byte(" "), MaxDocumentBytes+1), "the document must be 1 to"},
		"unknown field": {[]byte(`{"kind":"workspace","color":"red"}`), "the document is not a workspace exam document"},
		"two documents": {[]byte(`{"kind":"workspace"} {}`), "the document is not a workspace exam document"},
		"not JSON":      {[]byte(`kind: workspace`), "the document is not a workspace exam document"},
	}
	for name, c := range cases {
		_, err := f.importer.Import(context.Background(), "class-1", c.document, f.starter, f.grading, nil)
		if got := problemsOf(t, err); len(got) != 1 || !strings.HasPrefix(got[0], c.says) {
			t.Errorf("%s: %q", name, got)
		}
	}
	if len(f.repo.created) != 0 || f.graceAsked != 0 {
		t.Fatalf("stored %d exams, asked for the grace %d times", len(f.repo.created), f.graceAsked)
	}
}

// Every problem of the document's own settings is listed, in the order of the document, before those of its workspace.
func TestImportListsTheDocumentsProblemsInOrder(t *testing.T) {
	f := newImportFixture(t)
	doc := f.doc
	zero, loud := int64(0), 101
	opens := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	doc.Kind, doc.Title, doc.PIN, doc.DurationSeconds, doc.GraceSeconds, doc.MinVolumePercent = "exam", " ", "", 0, &zero, &loud
	doc.OpensAt, doc.ClosesAt = &opens, &opens
	doc.Tools = &calc.Tools{Version: 2}
	doc.Workspace.Resources.CPU = 0
	_, err := f.importDoc(t, doc)
	want := []string{
		`kind must be "workspace"`,
		"title is required and must be at most 512 bytes of text",
		"pin is required and must be at most 256 bytes of text",
		"duration_seconds must be a positive whole number of seconds",
		"grace_seconds must be a positive whole number of seconds",
		"min_volume_percent must be between 0 and 100",
		"opens_at must be earlier than closes_at",
		"tools.version must be 1",
		"workspace.resources.cpu must be 0.1 to 2 on this server",
	}
	if got := problemsOf(t, err); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(f.repo.created) != 0 || f.graceAsked != 0 {
		t.Fatalf("stored %d exams, asked for the grace %d times", len(f.repo.created), f.graceAsked)
	}
}

// Without a grace period or a minimum volume of its own, the exam takes the proctor's grace and the default volume. The stored
// document has no PIN; the exam row has it.
func TestImportTakesTheDefaultsTheDocumentLeavesOut(t *testing.T) {
	f := newImportFixture(t)
	doc := f.doc
	doc.GraceSeconds, doc.MinVolumePercent, doc.Title = nil, nil, "  Lab 1  "
	id, err := f.importDoc(t, doc)
	if err != nil || !validUUID(id) {
		t.Fatalf("%q, %v", id, err)
	}
	if len(f.repo.created) != 1 {
		t.Fatalf("stored %d exams", len(f.repo.created))
	}
	exam := f.repo.created[0]
	if exam.ExamID != id || exam.ClassID != "class-1" || exam.Title != "Lab 1" || exam.GraceSeconds != 45 || exam.MinVolumePercent != DefaultMinVolume ||
		exam.PIN != "exam-secret" || exam.Document.PIN != "" || f.graceAsked != 1 || !exam.CreatedAt.Equal(f.importer.Now()) {
		t.Fatalf("stored %+v, grace asked %d times", exam, f.graceAsked)
	}
	if exam.StarterHash != strings.TrimPrefix(doc.StarterBundle, "sha256:") || exam.GradingHash != strings.TrimPrefix(doc.GradingBundle, "sha256:") || exam.ImageHash != "" {
		t.Fatalf("hashes %q %q %q", exam.StarterHash, exam.GradingHash, exam.ImageHash)
	}
	for _, data := range [][]byte{f.starter, f.grading} {
		if _, err := f.importer.Blobs.Read(strings.TrimPrefix(bundleHash(data), "sha256:"), int64(len(data))); err != nil {
			t.Errorf("a bundle was not kept: %v", err)
		}
	}
}

func validUUID(id string) bool {
	return len(id) == 36 && strings.Count(id, "-") == 4
}

// A failure to ask for the proctor's grace, to keep a bundle or to store the exam is an error of the server, not of the package,
// and stores no exam.
func TestImportFailuresOfTheServerStoreNoExam(t *testing.T) {
	broken := errors.New("disk failure")
	t.Run("the proctor's grace", func(t *testing.T) {
		f := newImportFixture(t)
		f.importer.DefaultGrace = func(context.Context) (int64, error) { return 0, broken }
		doc := f.doc
		doc.GraceSeconds = nil
		if _, err := f.importDoc(t, doc); !errors.Is(err, broken) || len(f.repo.created) != 0 {
			t.Fatalf("%v, %d stored", err, len(f.repo.created))
		}
	})
	t.Run("a bundle", func(t *testing.T) {
		f := newImportFixture(t)
		file := filepath.Join(t.TempDir(), "not-a-folder")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		f.importer.Blobs = Blobs{dir: file}
		_, err := f.importDoc(t, f.doc)
		var problems *ValidationError
		if err == nil || errors.As(err, &problems) || len(f.repo.created) != 0 {
			t.Fatalf("%v, %d stored", err, len(f.repo.created))
		}
	})
	t.Run("the exam", func(t *testing.T) {
		f := newImportFixture(t)
		f.repo.fail = broken
		if _, err := f.importDoc(t, f.doc); !errors.Is(err, broken) {
			t.Fatalf("%v", err)
		}
	})
}

// The workspace's settings are checked against the server's limits; every problem is listed.
func TestImportChecksTheWorkspaceSettings(t *testing.T) {
	f := newImportFixture(t)
	doc := f.doc
	short, quick := int64(5), int64(5)
	doc.Workspace.Image = "Not An Image"
	doc.Workspace.Resources.MemoryMB = 4096
	doc.Workspace.Run = "make\nrun"
	doc.Workspace.Submit = make([]string, maxGlobs+1)
	for i := range doc.Workspace.Submit {
		doc.Workspace.Submit[i] = "src/*.c"
	}
	doc.Workspace.Ignore = []string{"../outside"}
	doc.Workspace.GradeTimeoutSeconds, doc.Workspace.SnapshotSeconds = &short, &quick
	_, err := f.importDoc(t, doc)
	got := problemsOf(t, err)
	sort.Strings(got)
	want := []string{
		`workspace.ignore has a pattern that is not a path from /work down: "../outside"`,
		"workspace.grade_timeout_seconds must be 10 to 1800",
		"workspace.image must be the name of a course image, such as cbe/cpp20",
		"workspace.resources.memory_mb must be 64 to 2048 on this server",
		"workspace.run must be one line of plain text of at most 1000 bytes",
		"workspace.snapshot_seconds must be 10 to 600",
		"workspace.submit has more than 50 patterns",
	}
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(f.runner.asked) != 0 {
		t.Fatalf("the runner was asked about %q", f.runner.asked)
	}
}
