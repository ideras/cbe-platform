package portalctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"exam-platform/internal/runner"
	"exam-platform/internal/storage"
)

// fakePodman is the runner account's container runtime: it lists images and records which ones it was told to remove.
type fakePodman struct {
	images  string
	failOn  map[string]bool
	calls   []string
	removed []string
}

func (p *fakePodman) run(_ context.Context, args []string, stdout, stderr io.Writer) error {
	p.calls = append(p.calls, strings.Join(args, " "))
	switch args[0] {
	case "images":
		_, _ = io.WriteString(stdout, p.images)
	case "rmi":
		if p.failOn[args[1]] {
			_, _ = io.WriteString(stderr, "Error: image is in use by a container\nsecond line\n")
			return errors.New("exit status 2")
		}
		p.removed = append(p.removed, args[1])
	}
	return nil
}

const examImages = `localhost/cbe/cpp20:latest	aaa111	510MB
localhost/cbe-course/nn-2026:latest	bbb222	320MB
localhost/cbe-exam/exam-live:aaaaaaaaaaaaaaaa	ccc333	40MB
localhost/cbe-exam/exam-live:bbbbbbbbbbbbbbbb	ddd444	41MB
localhost/cbe-exam/exam-gone:cccccccccccccccc	eee555	42MB
localhost/cbe-pending/exam-live:dddddddddddddddd	fff666	43MB
<none>:<none>	0099aa	12MB
<none>:<none>	0099aa	12MB
docker.io/library/alpine:3	abc777	8MB
`

type pruneRig struct {
	c      *classImage
	podman *fakePodman
	known  storage.KnownImages
}

func newPruneRig(t *testing.T) *pruneRig {
	t.Helper()
	return &pruneRig{c: newClassImage(t, pythonFile), podman: &fakePodman{images: examImages, failOn: map[string]bool{}},
		known: storage.KnownImages{Current: map[string]string{"exam-live": "aaaaaaaaaaaaaaaa"}}}
}

func (r *pruneRig) run(stdin string, interactive bool, args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	env := Env{Sys: r.c.f, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errs, Interactive: interactive, Exe: "/opt/cbe-portal/bin/cbe-portalctl", Version: "test",
		Podman: r.podman.run, KnownImages: func(context.Context, string) (storage.KnownImages, error) { return r.known, nil }}
	code := Main(args, env)
	return code, out.String(), errs.String()
}

func TestPruneRemovesOnlyWhatNoExamWantsAndAsksFirst(t *testing.T) {
	r := newPruneRig(t)
	if code, _, errs := r.run("", false, "image", "prune"); code != 1 || !strings.Contains(errs, "add --yes") || len(r.podman.removed) != 0 {
		t.Errorf("no terminal: exit %d, removed %v\n%s", code, r.podman.removed, errs)
	}
	if code, _, _ := r.run("n\n", true, "image", "prune"); code != 1 || len(r.podman.removed) != 0 {
		t.Errorf("answering no: exit %d, removed %v", code, r.podman.removed)
	}
	code, out, errs := r.run("y\n", true, "image", "prune")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	// An older build, the image of a deleted exam, a half-made image and an unnamed one (once, although listed twice): not the course
	// images, not the exam's current image, not another program's.
	want := "[localhost/cbe-exam/exam-live:bbbbbbbbbbbbbbbb localhost/cbe-exam/exam-gone:cccccccccccccccc localhost/cbe-pending/exam-live:dddddddddddddddd 0099aa]"
	if got := fmt.Sprint(r.podman.removed); got != want {
		t.Errorf("removed %s, want %s", got, want)
	}
	for _, why := range []string{"an older build", "its exam was deleted", "left by a build that did not finish", "no name"} {
		if !strings.Contains(out, why) {
			t.Errorf("the list does not say %q:\n%s", why, out)
		}
	}
}

func TestPruneKeepsWhatAContainerUsesAndGoesOn(t *testing.T) {
	r := newPruneRig(t)
	r.podman.failOn["localhost/cbe-exam/exam-live:bbbbbbbbbbbbbbbb"] = true
	code, _, errs := r.run("", false, "image", "prune", "--yes")
	if code != 1 || !strings.Contains(errs, "kept localhost/cbe-exam/exam-live:bbbbbbbbbbbbbbbb: Error: image is in use by a container") || strings.Contains(errs, "second line") {
		t.Errorf("exit %d\n%s", code, errs)
	}
	if len(r.podman.removed) != 3 {
		t.Errorf("the others were not removed: %v", r.podman.removed)
	}
}

func TestPruneWaitsForABuildAndSaysWhenThereIsNothingToRemove(t *testing.T) {
	r := newPruneRig(t)
	r.known.Building = true
	if code, _, errs := r.run("", false, "image", "prune", "--yes"); code != 1 || !strings.Contains(errs, "being built") || len(r.podman.calls) != 0 {
		t.Errorf("a build is going: exit %d, calls %v\n%s", code, r.podman.calls, errs)
	}
	r.known.Building = false
	r.podman.images = "localhost/cbe/cpp20:latest\taaa111\t510MB\nlocalhost/cbe-exam/exam-live:aaaaaaaaaaaaaaaa\tccc333\t40MB\n"
	if code, out, _ := r.run("", false, "image", "prune"); code != 0 || !strings.Contains(out, "Nothing to remove") {
		t.Errorf("nothing to remove: exit %d\n%s", code, out)
	}
}

func TestPruneNeedsRootAndHasHelp(t *testing.T) {
	r := newPruneRig(t)
	r.c.f.Root = false
	if code, _, errs := r.run("", false, "image", "prune", "--yes"); code != 1 || !strings.Contains(errs, "run it as root") {
		t.Errorf("not root: exit %d\n%s", code, errs)
	}
	r.c.f.Root = true
	for _, args := range [][]string{{"image", "prune", "--help"}, {"help", "image", "prune"}} {
		if code, out, errs := r.run("", false, args...); code != 0 || !strings.Contains(out, "cbe-portalctl image prune") {
			t.Errorf("%v: exit %d\n%s\n%s", args, code, out, errs)
		}
	}
	if code, _, errs := r.run("", false, "image", "prun"); code != 2 || !strings.Contains(errs, "did you mean image prune") {
		t.Errorf("a mistyped command: exit %d\n%s", code, errs)
	}
}

func TestARunnerOfAnOlderReleaseIsToldToRestart(t *testing.T) {
	r := newContainerRig(t)
	r.f.listErr = &runner.APIError{Status: http.StatusMethodNotAllowed}
	code, _, errs := r.run("", false, "container", "list")
	if code != 1 || !strings.Contains(errs, "older release") || !strings.Contains(errs, "cbe-portalctl restart") {
		t.Errorf("exit %d\n%s", code, errs)
	}
	r.f.listErr = &runner.APIError{Status: http.StatusInternalServerError, Message: "boom"}
	if _, _, errs := r.run("", false, "container", "list"); strings.Contains(errs, "older release") || !strings.Contains(errs, "is it running?") {
		t.Errorf("another failure: %s", errs)
	}
}
