package portalctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"exam-platform/internal/runner"
	"exam-platform/internal/storage"
)

// fakeContainers is the runner, and the database, as the container commands see them: it records what is asked, in order.
type fakeContainers struct {
	listing  runner.Listing
	known    map[string]storage.KnownSession
	listErr  error
	failOn   map[string]bool
	calls    []string
	removed  []string
	knownErr error
}

func (f *fakeContainers) List(context.Context) (runner.Listing, error) {
	f.calls = append(f.calls, "runner")
	return f.listing, f.listErr
}

func (f *fakeContainers) Remove(_ context.Context, session string) error {
	if f.failOn[session] {
		return errors.New("the runner is busy")
	}
	f.removed = append(f.removed, session)
	return nil
}

func (f *fakeContainers) read(context.Context, string) (map[string]storage.KnownSession, error) {
	f.calls = append(f.calls, "database")
	return f.known, f.knownErr
}

// containerRig is a configured server with the five kinds of containers: working, finished, orphan, removed (the server removed its
// workspace) and failed.
type containerRig struct {
	f *fakeContainers
	m *classImage
}

func newContainerRig(t *testing.T) *containerRig {
	t.Helper()
	c := newClassImage(t, pythonFile)
	f := &fakeContainers{failOn: map[string]bool{}, known: map[string]storage.KnownSession{
		"working-1":  {ExamID: "e1", ExamTitle: "Lab 1", Account: "0001", Student: "Ana López", Taking: true, State: "ready"},
		"finished-1": {ExamID: "e1", ExamTitle: "Lab 1", Account: "0002", State: "frozen"},
		"removed-1":  {ExamID: "e1", ExamTitle: "Lab 1", State: "removed"},
		"failed-1":   {ExamID: "e1", ExamTitle: "Lab 1", State: "failed"},
	}}
	line := func(session, state string, counted bool) runner.Container {
		return runner.Container{Session: session, Exam: "e1", State: state, MemoryMB: 1024, Counted: counted}
	}
	f.listing = runner.Listing{BudgetMB: 4096, CommittedMB: 1024, Containers: []runner.Container{
		line("working-1", "running", true), line("finished-1", "exited", false), line("orphan-1", "paused", false),
		line("removed-1", "exited", false), line("failed-1", "created", false), line("orphan-2", "missing", false),
	}}
	return &containerRig{f: f, m: c}
}

func (r *containerRig) run(stdin string, interactive bool, args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	env := Env{Sys: r.m.f, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errs, Interactive: interactive, Exe: "/opt/cbe-portal/bin/cbe-portalctl", Version: "test",
		Containers: r.f, Known: r.f.read}
	code := Main(args, env)
	return code, out.String(), errs.String()
}

// oneSpaced is a table's text with the padding between its columns taken out.
func oneSpaced(table string) string {
	var lines []string
	for _, line := range strings.Split(table, "\n") {
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	return strings.Join(lines, "\n")
}

func TestTheListSaysWhatEachContainerIsAndChangesNothing(t *testing.T) {
	r := newContainerRig(t)
	code, out, errs := r.run("", false, "container", "list")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	// Each container says whose it is; a name the database lacks, and a container it does not know, show a dash.
	for _, line := range []string{
		"SESSION ACCOUNT STUDENT EXAM STATE MEMORY COUNTED KIND",
		"working-1 0001 Ana López Lab 1 running 1024 MB yes working",
		"finished-1 0002 - Lab 1 exited 1024 MB no finished",
		"orphan-1 - - e1 paused 1024 MB no orphan",
	} {
		if !strings.Contains(oneSpaced(out), line) {
			t.Errorf("the list lacks the line %q:\n%s", line, out)
		}
	}
	for _, want := range []string{"working-1", "Lab 1", "working", "finished-1", "orphan", "removed", "failed", "6 containers; 1024 of 4096 MB of the memory budget counted; 3 left over"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
	if len(r.f.removed) != 0 {
		t.Errorf("listing removed %v", r.f.removed)
	}
	// The runner is asked before the database: a container made in between is then known to the database.
	if fmt.Sprint(r.f.calls) != "[runner database]" {
		t.Errorf("the order of the questions: %v", r.f.calls)
	}
}

func TestPruneRemovesOnlyWhatNothingWantsAndAsksFirst(t *testing.T) {
	r := newContainerRig(t)
	// With no one to ask, it does not guess.
	if code, _, errs := r.run("", false, "container", "prune"); code != 1 || !strings.Contains(errs, "add --yes") || len(r.f.removed) != 0 {
		t.Errorf("no terminal: exit %d, removed %v\n%s", code, r.f.removed, errs)
	}
	if code, _, _ := r.run("n\n", true, "container", "prune"); code != 1 || len(r.f.removed) != 0 {
		t.Errorf("answering no: exit %d, removed %v", code, r.f.removed)
	}
	code, out, errs := r.run("y\n", true, "container", "prune")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	if got := fmt.Sprint(r.f.removed); got != "[orphan-1 removed-1 orphan-2]" {
		t.Errorf("removed %s: the working, finished and failed ones stay", got)
	}
	// Nothing left to remove is said, and is not a failure.
	r.f.listing.Containers = r.f.listing.Containers[:2]
	if code, out, _ := r.run("", false, "container", "prune"); code != 0 || !strings.Contains(out, "Nothing to remove") {
		t.Errorf("nothing to remove: exit %d\n%s", code, out)
	}
}

func TestPruneKeepsGoingWhenOneContainerCannotBeRemoved(t *testing.T) {
	r := newContainerRig(t)
	r.f.failOn["orphan-1"] = true
	code, _, errs := r.run("", false, "container", "prune", "--yes")
	if code != 1 || !strings.Contains(errs, "orphan-1: the runner is busy") {
		t.Errorf("exit %d\n%s", code, errs)
	}
	if got := fmt.Sprint(r.f.removed); got != "[removed-1 orphan-2]" {
		t.Errorf("the others were not removed: %s", got)
	}
}

func TestADatabaseThatKnowsNoSessionIsNotTrusted(t *testing.T) {
	r := newContainerRig(t)
	r.f.known = map[string]storage.KnownSession{}
	code, _, errs := r.run("", false, "container", "prune", "--yes")
	if code != 1 || !strings.Contains(errs, "every container would look like a leftover") || len(r.f.removed) != 0 {
		t.Errorf("exit %d, removed %v\n%s", code, r.f.removed, errs)
	}
	if code, out, errs := r.run("", false, "container", "list"); code != 0 || !strings.Contains(errs, "is /opt/cbe-portal") && !strings.Contains(errs, "the server's database") || !strings.Contains(out, "orphan") {
		t.Errorf("the list still lists, with a warning: exit %d\n%s\n%s", code, out, errs)
	}
	if code, _, _ := r.run("", false, "container", "prune", "--yes", "--force"); code != 0 || len(r.f.removed) != 6 {
		t.Errorf("--force: exit %d, removed %v", code, r.f.removed)
	}
}

func TestRemoveRefusesAWorkingStudentAndAnythingItDoesNotKnow(t *testing.T) {
	r := newContainerRig(t)
	for name, args := range map[string][]string{
		"a working student": {"working-1"},
		"an unknown one":    {"nothing-here"},
		"one of two":        {"orphan-1", "working-1"},
	} {
		code, _, errs := r.run("", false, append([]string{"container", "remove", "--yes"}, args...)...)
		if code != 1 || len(r.f.removed) != 0 || !strings.Contains(errs, "nothing was removed") {
			t.Errorf("%s: exit %d, removed %v\n%s", name, code, r.f.removed, errs)
		}
		if name == "a working student" && !strings.Contains(errs, "a student (0001 Ana López) who is working in Lab 1") {
			t.Errorf("the refusal does not say who:\n%s", errs)
		}
	}
	if code, _, errs := r.run("", false, "container", "remove", "--yes", "finished-1", "failed-1"); code != 0 || fmt.Sprint(r.f.removed) != "[finished-1 failed-1]" {
		t.Errorf("by name: exit %d, removed %v\n%s", code, r.f.removed, errs)
	}
	r.f.removed = nil
	if code, _, _ := r.run("", false, "container", "remove", "--yes", "--force", "working-1"); code != 0 || fmt.Sprint(r.f.removed) != "[working-1]" {
		t.Errorf("--force: exit %d, removed %v", code, r.f.removed)
	}
	if code, _, errs := r.run("", false, "container", "remove"); code != 2 || !strings.Contains(errs, "one or more SESSION") {
		t.Errorf("no session: exit %d\n%s", code, errs)
	}
}

func TestTheContainerCommandsNeedRootAndARunnerThatAnswers(t *testing.T) {
	r := newContainerRig(t)
	r.m.f.Root = false
	if code, _, errs := r.run("", false, "container", "list"); code != 1 || !strings.Contains(errs, "run it as root") {
		t.Errorf("not root: exit %d\n%s", code, errs)
	}
	r.m.f.Root = true
	r.f.listErr = errors.New("connection refused")
	code, _, errs := r.run("", false, "container", "prune", "--yes")
	if code != 1 || !strings.Contains(errs, "is it running?") || len(r.f.removed) != 0 || len(r.f.calls) != 1 {
		t.Errorf("a runner that is down: exit %d, calls %v\n%s", code, r.f.calls, errs)
	}
	r.f.listErr, r.f.knownErr = nil, errors.New("unable to open database file")
	if code, _, errs := r.run("", false, "container", "prune", "--yes"); code != 1 || !strings.Contains(errs, "reading the exam server's database") || len(r.f.removed) != 0 {
		t.Errorf("a database that cannot be read: exit %d\n%s", code, errs)
	}
}

func TestTheContainerCommandsHaveHelp(t *testing.T) {
	r := newContainerRig(t)
	for _, args := range [][]string{{"container", "--help"}, {"help", "container", "list"}, {"container", "remove", "--help"}, {"help", "container", "prune"}} {
		if code, out, errs := r.run("", false, args...); code != 0 || !strings.Contains(out, "cbe-portalctl container") {
			t.Errorf("%v: exit %d\n%s\n%s", args, code, out, errs)
		}
	}
	if code, _, errs := r.run("", false, "container", "lst"); code != 2 || !strings.Contains(errs, "did you mean container list") {
		t.Errorf("a mistyped command: exit %d\n%s", code, errs)
	}
}
