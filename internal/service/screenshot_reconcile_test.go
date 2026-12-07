package service_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"exam-platform/internal/service"
)

// shot is a stored screenshot: what Upload answered, where its file is and the token of its session.
type shot struct {
	service.ScreenshotResult
	file, token string
}

// savedShot stores the first capture of an eligible focus loss of account, 21 seconds after it began (the fixture's
// threshold is 20 seconds).
func savedShot(t *testing.T, f *fixture, shots *service.Screenshots, root, account string) shot {
	t.Helper()
	f.clock.Set(epoch)
	login := f.login(t, account)
	loss := eligibleLoss(t, f, login.Token)
	f.clock.Set(epoch.Add(21 * time.Second))
	saved, err := shots.Upload(t.Context(), login.Token, loss, 0, nil, bytes.NewReader(imagePNG(t)))
	if err != nil {
		t.Fatal(err)
	}
	return shot{saved, filepath.Join(root, login.SessionID, fmtID(loss)+"-0.jpg"), login.Token}
}

func exists(t *testing.T, name string) bool {
	t.Helper()
	_, err := os.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestReconcileFinishesADeleteThatStoppedAndKeepsTheIntactScreenshots(t *testing.T) {
	f := answerFixture(t)
	shots, root := imageService(t, f)
	stopped := savedShot(t, f, shots, root, "0012")
	kept := savedShot(t, f, shots, root, "0034")
	// A delete that stopped between marking the row and removing it, as a purge interrupted by a restart leaves it.
	if _, err := f.raw.Exec(`UPDATE screenshots SET state='deleting' WHERE id=?`, stopped.ID); err != nil {
		t.Fatal(err)
	}
	report, err := shots.Reconcile(t.Context())
	if err != nil || report.RemovedRows != 1 || report.RemovedOrphans != 0 {
		t.Fatalf("reconcile = %+v, %v; want the one row being deleted removed", report, err)
	}
	if exists(t, stopped.file) || f.count(t, `SELECT count(*) FROM screenshots WHERE id=?`, stopped.ID) != 0 {
		t.Fatal("the screenshot being deleted kept its file or its row")
	}
	if !exists(t, kept.file) {
		t.Fatal("an intact screenshot lost its file")
	}
	if _, _, err := shots.Get(t.Context(), kept.ID, false); err != nil {
		t.Fatalf("an intact screenshot can no longer be read: %v", err)
	}
}

func TestReconcileForgetsARowWhosePathIsNotOneItWritesWithoutTouchingThatPath(t *testing.T) {
	f := answerFixture(t)
	shots, root := imageService(t, f)
	saved := savedShot(t, f, shots, root, "0012")
	// A path this server never writes (not <session>/<event>-<capture>.jpg) names a file that is not the screenshot's.
	other := filepath.Join(root, "elsewhere", "1-0.jpg")
	if err := os.MkdirAll(filepath.Dir(other), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("not a screenshot"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.raw.Exec(`UPDATE screenshots SET file_path='elsewhere/1-0.jpg' WHERE id=?`, saved.ID); err != nil {
		t.Fatal(err)
	}
	report, err := shots.Reconcile(t.Context())
	if err != nil || report.RemovedRows != 1 {
		t.Fatalf("reconcile = %+v, %v; want the row removed", report, err)
	}
	if f.count(t, `SELECT count(*) FROM screenshots WHERE id=?`, saved.ID) != 0 {
		t.Fatal("the row with a foreign path is still listed")
	}
	if !exists(t, other) {
		t.Fatal("the file the foreign path names was removed")
	}
}

func TestReconcileRemovesOnlyItsOwnLeftoversInSessionFolders(t *testing.T) {
	f := answerFixture(t)
	shots, root := imageService(t, f)
	login := f.login(t, "0012")
	session := filepath.Join(root, login.SessionID)
	stranger := filepath.Join(root, "not-a-session")
	for _, dir := range []string{session, stranger} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	leftover := filepath.Join(session, "7.png")
	keep := []string{
		filepath.Join(session, "notes.txt"), // a name this server does not write
		filepath.Join(session, "0.png"),     // not an image of an earlier version: those have a positive id
		filepath.Join(stranger, "7.png"),    // a folder that is not a session's is not looked into
		filepath.Join(stranger, ".pending-x"),
	}
	for _, name := range append([]string{leftover}, keep...) {
		if err := os.WriteFile(name, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := shots.Reconcile(t.Context())
	if err != nil || report.RemovedOrphans != 1 || report.RemovedRows != 0 {
		t.Fatalf("reconcile = %+v, %v; want only the leftover image removed", report, err)
	}
	if exists(t, leftover) {
		t.Fatal("the leftover image of an earlier version is still there")
	}
	for _, name := range keep {
		if !exists(t, name) {
			t.Fatalf("%s was removed", name)
		}
	}
}

func TestReconcileStopsAtALeftoverNameThatIsNotAFile(t *testing.T) {
	f := answerFixture(t)
	shots, root := imageService(t, f)
	login := f.login(t, "0012")
	session := filepath.Join(root, login.SessionID)
	if err := os.MkdirAll(session, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(session, "7.png")); err != nil {
		t.Skip(err)
	}
	if _, err := shots.Reconcile(t.Context()); err == nil || !strings.Contains(err.Error(), "nonregular") {
		t.Fatalf("reconcile = %v; want it refused", err)
	}
	if !exists(t, target) {
		t.Fatal("the file a link pointed to was removed")
	}
}

func TestAScreenshotFolderIsClaimedOnlyWhenItIsPrivateEmptyAndMarkedByThisDatabase(t *testing.T) {
	f := newFixture(t, 0)
	cases := map[string]struct {
		prepare func(t *testing.T, dir string)
		refusal string
	}{
		"others can read it": {func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows has no permission bits")
			}
			if err := os.Chmod(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}, "private"},
		"it holds files and no marker": {func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "stray.jpg"), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}, "not empty"},
		"the marker is not a file": {func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, ".exam-platform-owner"), 0700); err != nil {
				t.Fatal(err)
			}
		}, "ownership marker"},
		"the marker is another database's": {func(t *testing.T, dir string) {
			marker := "exam-platform screenshots v1\n" + strings.Repeat("0", 32) + "\n"
			if err := os.WriteFile(filepath.Join(dir, ".exam-platform-owner"), []byte(marker), 0600); err != nil {
				t.Fatal(err)
			}
		}, "another database"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := privateImageDir(t)
			c.prepare(t, dir)
			shots, err := service.NewScreenshots(f.store, f.sessions, dir)
			if err == nil {
				shots.Close()
				t.Fatal("the folder was claimed")
			}
			if !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("refusal = %v; want one about %q", err, c.refusal)
			}
		})
	}
	t.Run("an empty private folder", func(t *testing.T) {
		dir := privateImageDir(t)
		shots, err := service.NewScreenshots(f.store, f.sessions, dir)
		if err != nil {
			t.Fatal(err)
		}
		shots.Close()
		// The marker it wrote lets the same database claim the folder again after a restart.
		again, err := service.NewScreenshots(f.store, f.sessions, dir)
		if err != nil {
			t.Fatalf("the folder could not be claimed again: %v", err)
		}
		again.Close()
	})
}

func TestAnUploadIsRefusedBeforeItIsReadWhenItCannotNameACapture(t *testing.T) {
	f := answerFixture(t)
	shots, _ := imageService(t, f)
	login := f.login(t, "0012")
	loss := eligibleLoss(t, f, login.Token)
	f.clock.Set(epoch.Add(21 * time.Second))
	farFuture := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		token    string
		event    int64
		index    int
		clientAt *time.Time
		want     error
	}{
		"no event":                 {login.Token, 0, 0, nil, service.ErrInvalidInput},
		"a negative event":         {login.Token, -1, 0, nil, service.ErrInvalidInput},
		"a negative capture":       {login.Token, loss, -1, nil, service.ErrInvalidInput},
		"a time it cannot write":   {login.Token, loss, 0, &farFuture, service.ErrInvalidInput},
		"an unknown session":       {"not-a-token", loss, 0, nil, service.ErrInvalidToken},
		"a capture past the limit": {login.Token, loss, testPolicy().IncidentCaptures, nil, service.ErrScreenshotIneligible},
	} {
		if _, err := shots.Upload(t.Context(), c.token, c.event, c.index, c.clientAt, bytes.NewReader(imagePNG(t))); !errors.Is(err, c.want) {
			t.Errorf("%s: upload = %v, want %v", name, err, c.want)
		}
	}
	if f.count(t, `SELECT count(*) FROM screenshots`) != 0 {
		t.Fatal("a refused upload was stored")
	}
}

func TestARetriedCaptureIsOnlyADuplicateWhileItsScreenshotIsWhole(t *testing.T) {
	t.Run("being deleted", func(t *testing.T) {
		f := answerFixture(t)
		shots, root := imageService(t, f)
		saved := savedShot(t, f, shots, root, "0012")
		if _, err := f.raw.Exec(`UPDATE screenshots SET state='deleting' WHERE id=?`, saved.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := retry(t, shots, saved); !errors.Is(err, service.ErrScreenshotsPurged) {
			t.Fatalf("retry = %v, want the screenshot reported as purged", err)
		}
	})
	t.Run("file lost", func(t *testing.T) {
		f := answerFixture(t)
		shots, root := imageService(t, f)
		saved := savedShot(t, f, shots, root, "0012")
		if err := os.Remove(saved.file); err != nil {
			t.Fatal(err)
		}
		if result, err := retry(t, shots, saved); !errors.Is(err, service.ErrScreenshotUnavailable) {
			t.Fatalf("retry = %+v, %v; want it not reported as saved", result, err)
		}
	})
}

// retry uploads the capture saved again, as a client that did not get the first answer does.
func retry(t *testing.T, shots *service.Screenshots, saved shot) (service.ScreenshotResult, error) {
	t.Helper()
	return shots.Upload(t.Context(), saved.token, saved.EventLogID, saved.CaptureIndex, nil, bytes.NewReader(imagePNG(t)))
}

func TestAnAbsenceCountsForTheCapturesOnlyUntilContactWasLost(t *testing.T) {
	f := answerFixture(t)
	shots, _ := imageService(t, f)
	silent := f.login(t, "0012")
	inTouch := f.login(t, "0034")
	silentLoss := eligibleLoss(t, f, silent.Token)
	inTouchLoss := eligibleLoss(t, f, inTouch.Token)
	// The fixture's threshold is 20 s, a capture comes every 5 s after the second, and contact is lost 30 s after the last
	// heartbeat. Capture 3 needs more than 20 + 2×5 = 30 s of absence.
	f.clock.Set(epoch.Add(25 * time.Second))
	heartbeat(t, f, inTouch.Token)
	f.clock.Set(epoch.Add(45 * time.Second))
	if _, err := shots.Upload(t.Context(), silent.Token, silentLoss, 2, nil, bytes.NewReader(imagePNG(t))); err != nil {
		t.Fatalf("capture 2 of the silent student (30 s counted, 25 s needed): %v", err)
	}
	if _, err := shots.Upload(t.Context(), silent.Token, silentLoss, 3, nil, bytes.NewReader(imagePNG(t))); !errors.Is(err, service.ErrScreenshotIneligible) {
		t.Fatalf("capture 3 of the silent student = %v; only the 30 s before contact was lost count", err)
	}
	if _, err := shots.Upload(t.Context(), inTouch.Token, inTouchLoss, 3, nil, bytes.NewReader(imagePNG(t))); err != nil {
		t.Fatalf("capture 3 of the student still in touch (45 s counted): %v", err)
	}
}
