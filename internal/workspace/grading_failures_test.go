//go:build linux

package workspace_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
	"exam-platform/internal/workspace/workspacetest"
)

// runRepo is memRepo with what a run can meet once it is queued: a run that cannot be started, and an exam whose own image was
// never built.
type runRepo struct {
	*memRepo
	startFails map[int64]bool
}

func (r *runRepo) StartGrading(ctx context.Context, id int64, now time.Time) error {
	if r.startFails[id] {
		return errors.New("database is locked")
	}
	return r.memRepo.StartGrading(ctx, id, now)
}

func (r *runRepo) LatestImageBuild(context.Context, string, string) (workspace.ImageBuildRecord, error) {
	return workspace.ImageBuildRecord{}, workspace.ErrNotFound
}

// runGrader runs the grader until the run of id is over, or fails the test.
func runGrader(t *testing.T, grader *workspace.Grader, repo *memRepo, id int64) workspace.GradingRecord {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { grader.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		repo.mu.Lock()
		record := *repo.gradings[id]
		repo.mu.Unlock()
		if record.State == workspace.GradingDone || record.State == workspace.GradingFailed {
			return record
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("grading %d did not end", id)
	return workspace.GradingRecord{}
}

// What a run needs and no longer finds once it is queued fails it, in words, before the runner is asked anything.
func TestARunFailsInWordsWhenWhatItNeedsIsGone(t *testing.T) {
	cases := []struct {
		name   string
		change func(*memRepo)
		says   string
	}{
		{"the session", func(r *memRepo) { delete(r.sessions, "s00") }, "the student's session could not be read"},
		{"the grading folder", func(r *memRepo) { r.exam.GradingHash = "" }, "the exam has no grading folder any more"},
		{"the exam's own image", func(r *memRepo) { r.exam.ImageHash = "an-image-bundle" }, "the exam's own image has not been built, so it cannot be graded"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			grader, repo, fake := graderRigOver(t, 1, 1, func(r *memRepo) workspace.Repository { return &runRepo{memRepo: r} })
			var graded atomic.Int32
			fake.GradeHook = func(context.Context, workspacetest.GradeCall) (runner.GradeResult, error) {
				graded.Add(1)
				return runner.GradeResult{Stdout: `{"t1": {"passed": true}}`}, nil
			}
			id, err := grader.StartSession(context.Background(), "s00", 0)
			if err != nil {
				t.Fatal(err)
			}
			c.change(repo)
			got := runGrader(t, grader, repo, id)
			if got.State != workspace.GradingFailed || got.Failure != workspace.FailRunner || got.FailureText != c.says || got.FinishedAt == nil || graded.Load() != 0 {
				t.Fatalf("got %+v, graded %d times", got, graded.Load())
			}
		})
	}
}

// A run that is no longer waiting, or that cannot be marked as started, is left as it is, and the runs after it go on.
func TestARunThatIsOverOrCannotStartIsLeftAlone(t *testing.T) {
	over := &runRepo{startFails: map[int64]bool{2: true}}
	grader, repo, fake := graderRigOver(t, 3, 1, func(r *memRepo) workspace.Repository { over.memRepo = r; return over })
	var graded atomic.Int32
	fake.GradeHook = func(context.Context, workspacetest.GradeCall) (runner.GradeResult, error) {
		graded.Add(1)
		return runner.GradeResult{Stdout: `{"t1": {"passed": true}}`}, nil
	}
	for _, session := range []string{"s00", "s01", "s02"} {
		if _, err := grader.StartSession(context.Background(), session, 0); err != nil {
			t.Fatal(err)
		}
	}
	finished := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	repo.gradings[1].State, repo.gradings[1].FinishedAt = workspace.GradingDone, &finished
	if got := runGrader(t, grader, repo, 3); got.State != workspace.GradingDone || graded.Load() != 1 {
		t.Fatalf("the last run: %+v, graded %d times", got, graded.Load())
	}
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if first := repo.gradings[1]; first.State != workspace.GradingDone || first.FinishedAt != &finished {
		t.Errorf("the run that was over changed: %+v", first)
	}
	if second := repo.gradings[2]; second.State != workspace.GradingQueued || second.FinishedAt != nil {
		t.Errorf("the run that could not start changed: %+v", second)
	}
}
