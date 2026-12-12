//go:build linux

package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
)

// blobOf is the name the server keeps this content under.
func blobOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// takenAndFinished is a fixture whose exam one student took and finished, with a file of their own and a terminal transcript.
func takenAndFinished(t *testing.T) (*workspaceFixture, string) {
	t.Helper()
	f := newWorkspaceFixture(t, nil)
	login := f.loginReady(t, "0012")
	writeWork(t, f, login.SessionID, "own.txt", "only this student wrote this")
	if w := request(f.router, "POST", "/submit", `{"answers":{}}`, "Bearer "+login.SessionToken); w.Code != 200 {
		t.Fatalf("final submit = %d %s", w.Code, w.Body.String())
	}
	f.manager.SuperviseOnce(context.Background())
	dir := filepath.Join(f.dir, "transcripts", login.SessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1-1.cast"), []byte("typed"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f, login.SessionID
}

// deleteExam closes admission and deletes the exam, which the given number of students took.
func (f *workspaceFixture) deleteExam(t *testing.T, examID string, sessions int) {
	t.Helper()
	ctx := context.Background()
	catalog, err := f.publisher.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.CurrentExamID == examID {
		if _, err := f.publisher.Unpublish(ctx, examID, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.DeleteExam(ctx, examID, sessions); err != nil {
		t.Fatal(err)
	}
}

// importAgain imports the fixture's package as another exam of the class, which shares its two bundles.
func (f *workspaceFixture) importAgain(t *testing.T) string {
	t.Helper()
	body, contentType := importBody(t, document(f.starter, f.grading), f.starter, f.grading, nil)
	w := requestWithType(f.router, "POST", "/admin/class/"+apiClassID+"/workspace-exam", body, contentType, "Bearer "+testAdminToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("import = %d %s", w.Code, w.Body.String())
	}
	return decoded[struct {
		ID string `json:"exam_id"`
	}](t, w.Body.Bytes()).ID
}

func storedFiles(t *testing.T, f *workspaceFixture) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(filepath.Join(f.dir, "blobs"), func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeletingAWorkspaceExamRemovesItsContainersFilesAndTranscripts(t *testing.T) {
	f, session := takenAndFinished(t)
	ctx := context.Background()
	other := f.importAgain(t)
	own, starter, grading := blobOf([]byte("only this student wrote this")), blobOf(f.starter), blobOf(f.grading)
	if !f.blobs.Has(own) || !f.blobs.Has(starter) {
		t.Fatal("the files are not stored")
	}
	f.deleteExam(t, f.examID, 1)
	f.manager.CleanDeleted(ctx)
	if got := f.runner.State(session); got != "missing" {
		t.Errorf("the container is %s", got)
	}
	if f.blobs.Has(own) {
		t.Error("the student's file is still stored")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "transcripts", session)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the transcripts are still there: %v", err)
	}
	if !f.blobs.Has(starter) || !f.blobs.Has(grading) {
		t.Error("a file the other exam uses was removed")
	}
	f.deleteExam(t, other, 0)
	f.manager.CleanDeleted(ctx)
	if n := storedFiles(t, f); n != 0 {
		t.Errorf("%d files are left with no exam", n)
	}
}

// failingRemove is a runner that cannot remove a container just now.
type failingRemove struct{ workspace.RunnerAPI }

func (failingRemove) Remove(context.Context, string) error { return errors.New("the runner is busy") }

func TestWhatCannotBeRemovedIsTriedAgain(t *testing.T) {
	f, session := takenAndFinished(t)
	ctx := context.Background()
	f.deleteExam(t, f.examID, 1)
	broken := workspace.NewManager(workspace.Options{Repo: f.repo, Runner: failingRemove{f.runner}, Blobs: f.blobs, Logger: f.logger, Now: f.clock.Now,
		TranscriptDir: filepath.Join(f.dir, "transcripts")})
	broken.CleanDeleted(ctx)
	if got := f.runner.State(session); got == "missing" {
		t.Fatal("the container was removed")
	}
	f.manager.CleanDeleted(ctx)
	if got := f.runner.State(session); got != "missing" {
		t.Errorf("the container is %s after trying again", got)
	}
}

func TestFilesAreNotRemovedWhileOthersAreBeingStored(t *testing.T) {
	f, _ := takenAndFinished(t)
	ctx := context.Background()
	own := blobOf([]byte("only this student wrote this"))
	f.deleteExam(t, f.examID, 1)
	done := f.blobs.Keep()
	f.manager.CleanDeleted(ctx)
	if !f.blobs.Has(own) {
		t.Error("a file was removed while one was being stored")
	}
	done()
	f.manager.CleanDeleted(ctx)
	if f.blobs.Has(own) {
		t.Error("the file is still stored")
	}
}

// failingImage is a runner that cannot remove an image just now.
type failingImage struct{ workspace.RunnerAPI }

func (failingImage) RemoveImage(context.Context, string) error {
	return errors.New("the image is in use")
}

func TestDeletingAnExamRemovesTheImagesTheRunnerBuiltForIt(t *testing.T) {
	f := imageFixture(t)
	ctx := context.Background()
	name := runner.BuiltName(f.examID, f.built(t).Build.Hash)
	if f.runner.Built[name] == "" {
		t.Fatalf("the runner has no %s: %v", name, f.runner.Built)
	}
	f.deleteExam(t, f.examID, 0)

	// The runner cannot just now: the image stays listed, and the exam's other things go on.
	broken := workspace.NewManager(workspace.Options{Repo: f.repo, Runner: failingImage{f.runner}, Blobs: f.blobs, Logger: f.logger, Now: f.clock.Now,
		TranscriptDir: filepath.Join(f.dir, "transcripts")})
	broken.CleanDeleted(ctx)
	if f.runner.Built[name] == "" {
		t.Fatal("the image was removed by a runner that could not")
	}
	if images, err := f.repo.DeletedImages(ctx); err != nil || len(images) != 1 || images[0] != name {
		t.Fatalf("the list of images to remove = %v, %v", images, err)
	}

	f.manager.CleanDeleted(ctx)
	if f.runner.Built[name] != "" {
		t.Errorf("the image is still there: %v", f.runner.Built)
	}
	if images, _ := f.repo.DeletedImages(ctx); len(images) != 0 {
		t.Errorf("the image is still listed: %v", images)
	}
}

func TestAnExamWithNoImageOfItsOwnHasNoImageToRemove(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	f.deleteExam(t, f.examID, 0)
	if images, err := f.repo.DeletedImages(context.Background()); err != nil || len(images) != 0 {
		t.Errorf("images to remove = %v, %v", images, err)
	}
}
