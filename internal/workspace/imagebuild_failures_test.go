//go:build linux

package workspace_test

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
	"exam-platform/internal/workspace/workspacetest"
)

// buildRepo is the part of the repository the image builder uses, in memory, with the failures a build can meet once it is
// queued: an exam that cannot be read, and a build that cannot be marked as started.
type buildRepo struct {
	workspace.Repository
	mu         sync.Mutex
	exam       workspace.ExamRecord
	examFails  bool
	startFails map[int64]bool
	builds     map[int64]*workspace.ImageBuildRecord
	finished   []int64
}

func (r *buildRepo) Exam(context.Context, string) (workspace.ExamRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.examFails {
		return workspace.ExamRecord{}, errors.New("database is locked")
	}
	return r.exam, nil
}

func (r *buildRepo) CreateImageBuild(_ context.Context, examID, bundleHash string, rebuild bool, now time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := int64(len(r.builds) + 1)
	r.builds[id] = &workspace.ImageBuildRecord{ID: id, ExamID: examID, BundleHash: bundleHash, Rebuild: rebuild, State: workspace.BuildQueued, QueuedAt: now}
	return id, nil
}

func (r *buildRepo) ImageBuild(_ context.Context, id int64) (workspace.ImageBuildRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if build, ok := r.builds[id]; ok {
		return *build, nil
	}
	return workspace.ImageBuildRecord{}, workspace.ErrNotFound
}

func (r *buildRepo) StartImageBuild(_ context.Context, id int64, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.startFails[id] {
		return errors.New("database is locked")
	}
	r.builds[id].State, r.builds[id].StartedAt = workspace.BuildRunning, &now
	return nil
}

func (r *buildRepo) FinishImageBuild(_ context.Context, record workspace.ImageBuildRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copy := record
	r.builds[record.ID] = &copy
	r.finished = append(r.finished, record.ID)
	return nil
}

func (r *buildRepo) UpdateImageBuildLog(context.Context, int64, string) error { return nil }

func (r *buildRepo) build(id int64) workspace.ImageBuildRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return *r.builds[id]
}

// builderRig has an exam with an image bundle and a builder over the fake runner, which counts the builds it is asked for.
func builderRig(t *testing.T) (*workspace.ImageBuilder, *buildRepo, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	fake := workspacetest.New(dir)
	t.Cleanup(fake.Close)
	var asked atomic.Int32
	fake.BuildHook = func(context.Context, workspacetest.BuildCall) (runner.BuildResult, error) {
		asked.Add(1)
		return runner.BuildResult{}, errors.New("the fake does not build")
	}
	blobs, err := workspace.NewBlobs(dir + "/blobs")
	if err != nil {
		t.Fatal(err)
	}
	var buildContext bytes.Buffer
	archive := tar.NewWriter(&buildContext)
	containerfile := "FROM cbe/cpp20\n"
	_ = archive.WriteHeader(&tar.Header{Name: "Containerfile", Mode: 0o644, Size: int64(len(containerfile)), Typeflag: tar.TypeReg})
	_, _ = archive.Write([]byte(containerfile))
	_ = archive.Close()
	bundle, err := blobs.PutBytes(buildContext.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	repo := &buildRepo{builds: map[int64]*workspace.ImageBuildRecord{}, startFails: map[int64]bool{},
		exam: workspace.ExamRecord{ExamID: "exam", ImageHash: bundle, Document: workspace.Document{Workspace: workspace.Settings{Image: "cbe/cpp20"}}}}
	manager := workspace.NewManager(workspace.Options{Repo: repo, Runner: fake, Blobs: blobs})
	t.Cleanup(manager.Close)
	return workspace.NewImageBuilder(manager), repo, &asked
}

// runBuilder runs the builder until the build of id is over, or fails the test.
func runBuilder(t *testing.T, builder *workspace.ImageBuilder, repo *buildRepo, id int64) workspace.ImageBuildRecord {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { builder.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if build := repo.build(id); build.State == workspace.BuildFailed || build.State == workspace.BuildOK {
			return build
		}
	}
	t.Fatalf("build %d did not end", id)
	return workspace.ImageBuildRecord{}
}

// What a build needs and no longer finds once it is queued fails it, in words, before the runner is asked anything.
func TestABuildFailsInWordsWhenWhatItNeedsIsGone(t *testing.T) {
	cases := []struct {
		name   string
		change func(*buildRepo)
		says   string
	}{
		{"the exam", func(r *buildRepo) { r.examFails = true }, "the exam could not be read"},
		{"the image bundle", func(r *buildRepo) {
			r.builds[1].BundleHash = "0000000000000000000000000000000000000000000000000000000000000000"
		}, "the exam's image bundle cannot be read"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			builder, repo, asked := builderRig(t)
			if _, err := builder.Start(context.Background(), "exam", false); err != nil {
				t.Fatal(err)
			}
			repo.mu.Lock()
			c.change(repo)
			repo.mu.Unlock()
			got := runBuilder(t, builder, repo, 1)
			if got.State != workspace.BuildFailed || got.Failure != workspace.BuildFailRunner || got.Message != c.says || got.FinishedAt == nil || asked.Load() != 0 {
				t.Fatalf("got %+v, the runner was asked %d times", got, asked.Load())
			}
		})
	}
}

// A build that is no longer waiting, or that cannot be marked as started, is left as it is, and the builds after it go on.
func TestABuildThatIsOverOrCannotStartIsLeftAlone(t *testing.T) {
	builder, repo, asked := builderRig(t)
	repo.startFails[2] = true
	// The store refuses a second build of an exam while one waits; this repository lets the test queue three.
	for i := 0; i < 3; i++ {
		if _, err := builder.Start(context.Background(), "exam", false); err != nil {
			t.Fatal(err)
		}
	}
	finished := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	repo.mu.Lock()
	repo.builds[1].State, repo.builds[1].FinishedAt = workspace.BuildOK, &finished
	repo.mu.Unlock()
	if got := runBuilder(t, builder, repo, 3); got.State != workspace.BuildFailed || asked.Load() != 1 {
		t.Fatalf("the last build: %+v, the runner was asked %d times", got, asked.Load())
	}
	if first := repo.build(1); first.State != workspace.BuildOK || first.FinishedAt != &finished {
		t.Errorf("the build that was over changed: %+v", first)
	}
	if second := repo.build(2); second.State != workspace.BuildQueued || second.StartedAt != nil {
		t.Errorf("the build that could not start changed: %+v", second)
	}
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if len(repo.finished) != 1 || repo.finished[0] != 3 {
		t.Errorf("finished builds %v", repo.finished)
	}
}
