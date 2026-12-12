//go:build linux

package httpapi

import (
	"context"
	"os"
	"testing"

	"exam-platform/internal/storage"
)

func TestTheCommandThatLooksAtContainersKnowsWhoMayStillBeWorking(t *testing.T) {
	f, finished := takenAndFinished(t)
	login := f.loginReady(t, "0034")
	working := login.SessionID
	ctx := context.Background()
	before, _ := os.ReadDir(f.dir)

	known, err := storage.KnownWorkspaceSessions(ctx, f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := known[working]; got.ExamID != f.examID || got.ExamTitle != "Lab 1" || got.State != "ready" || !got.Taking {
		t.Errorf("a student at work = %+v", got)
	}
	if got := known[finished]; got.State != "frozen" || got.Taking {
		t.Errorf("a student who finished = %+v", got)
	}
	// Each is named from the class list, so that the command can say whose container is whose.
	for session, want := range map[string][2]string{working: {"0034", "Grace"}, finished: {"0012", "Ada"}} {
		if got := known[session]; got.Account != want[0] || got.Student != want[1] {
			t.Errorf("whose session: %+v, want %v", got, want)
		}
	}
	if after, _ := os.ReadDir(f.dir); len(after) != len(before) {
		t.Errorf("reading the database made files: %d before, %d after", len(before), len(after))
	}
	// A session the database lost (its exam was deleted) is not known: that is what makes its container a leftover.
	if w := request(f.router, "POST", "/submit", `{"answers":{}}`, "Bearer "+login.SessionToken); w.Code != 200 {
		t.Fatalf("submit = %d %s", w.Code, w.Body.String())
	}
	f.deleteExam(t, f.examID, 2)
	if known, err = storage.KnownWorkspaceSessions(ctx, f.dbPath); err != nil || len(known) != 0 {
		t.Errorf("after the exam was deleted the database knows %v, %v", known, err)
	}
}

func TestADatabaseWithNoWorkspaceTablesIsAnErrorNotAnEmptyList(t *testing.T) {
	path := t.TempDir() + "/other.db"
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if known, err := storage.KnownWorkspaceSessions(context.Background(), path); err == nil {
		t.Errorf("an empty file was read as a database with %v", known)
	}
}

func TestTheCommandThatPrunesImagesKnowsWhichBuildIsCurrent(t *testing.T) {
	f := imageFixture(t)
	ctx := context.Background()
	other := f.importAgain(t)
	known, err := storage.KnownExamImages(ctx, f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if hash, exists := known.Current[f.examID]; !exists || hash != "" || known.Building {
		t.Fatalf("before the build: %v, %v", known.Current, known.Building)
	}
	if _, exists := known.Current[other]; !exists {
		t.Error("an exam with no image of its own is not known")
	}
	hash := f.built(t).Build.Hash
	if known, err = storage.KnownExamImages(ctx, f.dbPath); err != nil || known.Current[f.examID] != hash || known.Building {
		t.Errorf("after the build: %v, %v, %v (want %s)", known.Current, known.Building, err, hash)
	}
	f.deleteExam(t, f.examID, 0)
	if known, _ = storage.KnownExamImages(ctx, f.dbPath); func() bool { _, exists := known.Current[f.examID]; return exists }() {
		t.Error("a deleted exam is still known")
	}
}
