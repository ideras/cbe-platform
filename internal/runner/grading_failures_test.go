package runner

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// failingRuntime is the fake runtime with one step of a run made to fail.
type failingRuntime struct {
	Runtime
	step string
}

var errStep = errors.New("the runtime gave up")

func (f *failingRuntime) CopyTo(ctx context.Context, name, folder string, archive io.Reader) error {
	if f.step == "copy" {
		return errStep
	}
	return f.Runtime.CopyTo(ctx, name, folder, archive)
}

func (f *failingRuntime) Attach(ctx context.Context, name string, limit int64) (Collector, error) {
	if f.step == "attach" {
		return nil, errStep
	}
	return f.Runtime.Attach(ctx, name, limit)
}

func (f *failingRuntime) Start(ctx context.Context, name string) error {
	if f.step == "start" {
		return errStep
	}
	return f.Runtime.Start(ctx, name)
}

func (f *failingRuntime) Wait(ctx context.Context, name string) (int, error) {
	if f.step == "wait" {
		return 0, errStep
	}
	return f.Runtime.Wait(ctx, name)
}

// leftNothing fails the test when a run left a container, a /work folder, a copy of its bundle or its note.
func (r *rig) leftNothing(t *testing.T, what string) {
	t.Helper()
	r.rt.mu.Lock()
	left := len(r.rt.containers)
	r.rt.mu.Unlock()
	r.quota.mu.Lock()
	folders := len(r.quota.folders)
	r.quota.mu.Unlock()
	if left != 0 || folders != 0 {
		t.Errorf("%s: left %d containers and %d folders", what, left, folders)
	}
	if entries, _ := os.ReadDir(r.cfg.GradeRoot); len(entries) != 0 {
		t.Errorf("%s: the bundle's folder is still there", what)
	}
	if entries, _ := os.ReadDir(r.svc.gradeNotes()); len(entries) != 0 {
		t.Errorf("%s: the run's note is still there", what)
	}
}

// A run that fails at any step after its note is written says which step, and leaves nothing behind.
func TestARunThatFailsPartWayLeavesNothing(t *testing.T) {
	for _, c := range []struct {
		step, says string
		fail       func(*rig)
	}{
		{"quota", "the /work folder of the run", func(r *rig) { r.quota.fail = errors.New("no quota") }},
		{"create", "the grading container", func(r *rig) { r.rt.failCreate = errors.New("the runtime is down") }},
		{"copy", "putting the submission in /work", nil},
		{"attach", "attaching to the grading container", nil},
		{"start", "starting the grading container", nil},
		{"wait", "waiting for the grading container", nil},
	} {
		t.Run(c.step, func(t *testing.T) {
			r := newRig(t)
			if c.fail != nil {
				c.fail(r)
			} else {
				r.svc.rt = &failingRuntime{Runtime: r.rt, step: c.step}
			}
			_, err := r.grade(t, "g1", map[string]string{"a.cpp": "int a;\n"})
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("err = %v, want a mention of %q", err, c.says)
			}
			r.leftNothing(t, c.step)
		})
	}
}

// A run whose folders cannot be made fails before it makes a container.
func TestARunWhoseFoldersCannotBeMadeFails(t *testing.T) {
	for _, c := range []struct {
		what  string
		block func(*rig) string
	}{
		{"the notes folder", func(r *rig) string { return r.svc.gradeNotes() }},
		{"the note", func(r *rig) string {
			if err := os.MkdirAll(r.svc.gradeNotes(), 0o700); err != nil {
				t.Fatal(err)
			}
			return r.svc.gradeNotePath("g1")
		}},
		{"the bundle's folder", func(r *rig) string { return r.cfg.GradeRoot }},
	} {
		t.Run(c.what, func(t *testing.T) {
			r := newRig(t)
			path := c.block(r)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			// A folder where a file must go, or a file where a folder must go.
			if strings.HasSuffix(path, ".json") {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("in the way"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := r.grade(t, "g1", map[string]string{"a.cpp": "int a;\n"}); err == nil {
				t.Fatal("graded")
			}
			if len(r.rt.specs) != 0 || len(r.quota.folders) != 0 {
				t.Errorf("made %d containers and %v", len(r.rt.specs), r.quota.folders)
			}
		})
	}
}

// A request that ends while it waits for a place, or while its run goes, ends the run with the request's error, and leaves nothing.
func TestARunWhoseRequestEndsReturnsTheRequestsError(t *testing.T) {
	r := newRig(t)
	for len(r.svc.gradeSlots) < cap(r.svc.gradeSlots) {
		r.svc.gradeSlots <- struct{}{}
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.svc.Grade(ended, r.gradeRequest("g1"), bytes.NewReader(archive(t, map[string]string{"a": "x"})), bytes.NewReader(archive(t, theBundle)))
	if !errors.Is(err, context.Canceled) || len(r.rt.specs) != 0 {
		t.Fatalf("waiting for a place: %v, %d containers", err, len(r.rt.specs))
	}
	for len(r.svc.gradeSlots) > 0 {
		<-r.svc.gradeSlots
	}

	running, stop := context.WithCancel(context.Background())
	defer stop()
	r.rt.run = func(context.Context, *fakeContainer) (int, Output) {
		stop()
		return 0, Output{Stdout: []byte(`{}`)}
	}
	_, err = r.svc.Grade(running, r.gradeRequest("g2"), bytes.NewReader(archive(t, map[string]string{"a": "x"})), bytes.NewReader(archive(t, theBundle)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("while running: %v", err)
	}
	r.leftNothing(t, "while running")
}

// headersTar makes a tar of the headers, each regular file with its content.
func headersTar(t *testing.T, headers ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(h.Name))
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := w.Write([]byte(h.Name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A bundle is written as sanitize left it: folders 0755, files with their modes (so grade can run), links as they are, and a file in
// a folder the archive does not list gets that folder. What is not a folder, file or link is not written.
func TestABundleIsExtractedAsItIs(t *testing.T) {
	dir := t.TempDir()
	bundle := headersTar(t,
		&tar.Header{Name: "tests/", Typeflag: tar.TypeDir, Mode: 0o700},
		&tar.Header{Name: "tests/a.txt", Typeflag: tar.TypeReg, Mode: 0o644},
		&tar.Header{Name: "grade", Typeflag: tar.TypeReg, Mode: 0o755},
		&tar.Header{Name: "deep/er/b.txt", Typeflag: tar.TypeReg, Mode: 0o644},
		&tar.Header{Name: "links/latest", Typeflag: tar.TypeSymlink, Linkname: "../tests/a.txt"},
		&tar.Header{Name: "pipe", Typeflag: tar.TypeFifo, Mode: 0o644},
	)
	if err := extractBundle(bytes.NewReader(bundle), dir); err != nil {
		t.Fatal(err)
	}
	modes := map[string]os.FileMode{"tests": 0o755, "tests/a.txt": 0o644, "grade": 0o755, "deep/er": 0o755, "deep/er/b.txt": 0o644}
	for name, want := range modes {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", name, info.Mode().Perm(), want)
		}
	}
	if content, err := os.ReadFile(filepath.Join(dir, "grade")); err != nil || string(content) != "grade" {
		t.Errorf("grade = %q %v", content, err)
	}
	// Windows stores a link's target with backslashes (os.Symlink rewrites the slashes); the runner itself runs on Linux.
	if link, err := os.Readlink(filepath.Join(dir, "links", "latest")); err != nil || link != filepath.FromSlash("../tests/a.txt") {
		t.Errorf("the link = %q %v", link, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "pipe")); !os.IsNotExist(err) {
		t.Errorf("the pipe was written: %v", err)
	}
}

// A bundle that cannot be written as it is fails: a broken archive, a name given twice, and a file, folder or link where another
// entry is.
func TestABundleThatCannotBeExtractedFails(t *testing.T) {
	broken := headersTar(t, &tar.Header{Name: "grade", Typeflag: tar.TypeReg, Mode: 0o755})
	for name, bundle := range map[string][]byte{
		"not an archive":             bytes.Repeat([]byte("x"), 1024),
		"cut short":                  broken[:514],
		"a file twice":               headersTar(t, &tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}, &tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}),
		"a file in a file":           headersTar(t, &tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}, &tar.Header{Name: "a/b", Typeflag: tar.TypeReg, Mode: 0o644}),
		"a folder at a file":         headersTar(t, &tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}, &tar.Header{Name: "a/", Typeflag: tar.TypeDir, Mode: 0o755}),
		"a link at a file":           headersTar(t, &tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}, &tar.Header{Name: "a", Typeflag: tar.TypeSymlink, Linkname: "b"}),
		"a link in a file":           headersTar(t, &tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}, &tar.Header{Name: "a/l", Typeflag: tar.TypeSymlink, Linkname: "b"}),
		"a file through a dead link": headersTar(t, &tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "nowhere/x"}, &tar.Header{Name: "l", Typeflag: tar.TypeReg, Mode: 0o644}),
	} {
		if err := extractBundle(bytes.NewReader(bundle), t.TempDir()); err == nil {
			t.Errorf("%s: extracted", name)
		}
	}
}

// A container of the session that has no note (the runner stopped between making it and writing the note) is taken over: the note
// is written, and the starter counts as put in once the container has been started.
func TestAContainerWithoutItsNoteIsTakenOver(t *testing.T) {
	for _, started := range []bool{false, true} {
		r := newRig(t)
		ctx := context.Background()
		if _, err := r.svc.Create(ctx, r.request("s1")); err != nil {
			t.Fatal(err)
		}
		name := ContainerName("exam1", "s1")
		if started {
			if err := r.rt.Start(ctx, name); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Remove(r.svc.metaPath("s1")); err != nil {
			t.Fatal(err)
		}
		status, err := r.svc.Create(ctx, r.request("s1"))
		if err != nil {
			t.Fatal(err)
		}
		note, err := r.svc.readMeta("s1")
		if err != nil || note.Name != name || note.Seeded != started || status.Seeded != started {
			t.Errorf("started %v: note %+v %v, status %+v", started, note, err, status)
		}
		if len(r.rt.specs) != 1 {
			t.Errorf("started %v: %d containers were made", started, len(r.rt.specs))
		}
	}
}

// A session whose socket folder or note cannot be written gets no container, and its /work folder is removed.
func TestACreateThatCannotWriteItsFoldersLeavesNothing(t *testing.T) {
	r := newRig(t)
	if err := os.MkdirAll(filepath.Dir(r.cfg.RunRoot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(r.cfg.RunRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.cfg.RunRoot, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Create(context.Background(), r.request("s1")); err == nil || len(r.rt.specs) != 0 || len(r.quota.folders) != 0 {
		t.Errorf("a socket folder that cannot be made: %v, %d containers, %v", err, len(r.rt.specs), r.quota.folders)
	}

	r = newRig(t)
	if err := os.Mkdir(r.svc.metaPath("s2")+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Create(context.Background(), r.request("s2")); err == nil {
		t.Fatal("created without a note")
	}
	r.rt.mu.Lock()
	left := len(r.rt.containers)
	r.rt.mu.Unlock()
	if left != 0 || len(r.quota.folders) != 0 {
		t.Errorf("a note that cannot be written left %d containers and %v", left, r.quota.folders)
	}
	if _, err := os.Stat(filepath.Join(r.cfg.RunRoot, "s2")); !os.IsNotExist(err) {
		t.Errorf("the socket folder was left: %v", err)
	}
}
