package imagecheck

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// failing is the rig's runtime with one of its commands failing: the n-th time it is asked (from 1), or every time when n is 0.
func failing(r *rig, command string, n int, err error) Podman {
	asked := 0
	return func(ctx context.Context, args []string, stdout, stderr io.Writer) error {
		if strings.Join(args, " ") == command || strings.HasPrefix(strings.Join(args, " "), command+" ") {
			asked++
			if n == 0 || asked == n {
				r.fake.calls = append(r.fake.calls, args)
				return err
			}
		}
		return r.fake.run(ctx, args, stdout, stderr)
	}
}

// The second build from nothing is a build like the first: when it fails, that is the problem, and the images are still taken away.
func TestASecondBuildFromNothingThatFailsIsSaid(t *testing.T) {
	r := newRig(t, pythonFile)
	r.options.Reproducible = true
	r.fake.buildErr = map[int]error{3: errors.New("exit status 1")}
	result := r.check(t)
	if result.OK || result.Problem != "the second build from nothing: the build of the Containerfile failed: exit status 1 (the output above says which step)" {
		t.Errorf("%+v\n%s", result, r.out)
	}
	if removed := r.fake.called("rmi"); len(removed) != 2 {
		t.Errorf("the images were not taken away after the second build: %v", r.fake.calls)
	}
}

// An image that cannot be read, or named, stops the check: it is an error, not an image that failed.
func TestAnImageThatCannotBeReadOrNamedStopsTheCheck(t *testing.T) {
	for _, test := range []struct {
		name    string
		setup   func(r *rig)
		problem string
	}{
		{"the first image", func(r *rig) { r.options.Podman = failing(r, "image inspect", 1, errors.New("no such image")) },
			"the image that was built cannot be read: no such image"},
		{"the first image, read", func(r *rig) { r.fake.inspected = "not json" }, ""},
		{"the image built again", func(r *rig) {
			r.options.Reproducible = true
			r.options.Podman = failing(r, "image inspect", 2, errors.New("no such image"))
		}, "the image that was built again cannot be read: no such image"},
		{"the image built again, read", func(r *rig) { r.options.Reproducible = true; r.fake.again = "not json" }, ""},
		{"naming it", func(r *rig) {
			r.options.Name = "localhost/cbe-course/nn-2026"
			r.options.Podman = failing(r, "tag", 0, errors.New("no room"))
		}, "naming the image: no room"},
	} {
		r := newRig(t, pythonFile)
		test.setup(r)
		result, err := Check(context.Background(), r.options)
		if err == nil || test.problem != "" && err.Error() != test.problem || result.OK || result.Problem != "" {
			t.Errorf("%s: %v %+v\n%s", test.name, err, result, r.out)
		}
		if removed := r.fake.called("rmi"); len(removed) == 0 {
			t.Errorf("%s: the images were not taken away: %v", test.name, r.fake.calls)
		}
	}
}

// A runtime that does not say which options it builds with stops the check before anything is built: a guess would fail in the middle of a build, or
// give an image that another build of the same files does not.
func TestARuntimeThatDoesNotSayItsBuildOptionsStopsTheCheck(t *testing.T) {
	r := newRig(t, pythonFile)
	r.options.Podman = failing(r, "build --help", 1, errors.New("exit status 125"))
	if _, err := Check(context.Background(), r.options); err == nil || !strings.HasPrefix(err.Error(), "the container runtime does not say which options it builds with: exit status 125") || r.fake.builds != 0 {
		t.Errorf("%v, %d builds", err, r.fake.builds)
	}
}

// With nowhere to say it, the check still does it all.
func TestACheckWithNoOutputStillChecks(t *testing.T) {
	r := newRig(t, pythonFile)
	r.options.Out = nil
	if result := r.check(t); !result.OK || len(r.fake.called("run")) != 1 {
		t.Errorf("%+v %v", result, r.fake.calls)
	}
}
