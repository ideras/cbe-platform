package runner

import (
	"context"
	"errors"
	"testing"
)

func TestAnExamsBuiltImageIsRemovedByItsNameAndNothingElseIs(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	client := r.api(t)
	exam, build := "exam-one", "0123456789abcdef"
	reference := BuiltReference(exam, build)
	r.rt.addImage(reference, ImageInfo{ID: "sha256:built", Labels: map[string]string{LabelBuildExam: exam, LabelBuildHash: build}})
	r.rt.addImage("localhost/cbe/cpp20", ImageInfo{ID: "sha256:course"})
	// Another exam's label under this name is not this exam's image.
	other := BuiltReference("exam-two", build)
	r.rt.addImage(other, ImageInfo{ID: "sha256:other", Labels: map[string]string{LabelBuildExam: "exam-one", LabelBuildHash: build}})

	for _, name := range []string{"localhost/cbe/cpp20", "cbe/cpp20", "cbe-exam/exam-one", "cbe-exam/exam-one:latest", "cbe-exam/../x:0123456789abcdef", ""} {
		if err := client.RemoveImage(ctx, name); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%q: %v, want a bad request", name, err)
		}
	}
	if err := client.RemoveImage(ctx, BuiltName("exam-two", build)); !errors.Is(err, ErrNotApproved) || !r.rt.images[other] {
		t.Errorf("an image that was not built for that exam: %v (still there: %v)", err, r.rt.images[other])
	}
	if err := client.RemoveImage(ctx, BuiltName(exam, build)); err != nil || r.rt.images[reference] {
		t.Fatalf("removing it: %v (still there: %v)", err, r.rt.images[reference])
	}
	if !r.rt.images["localhost/cbe/cpp20"] {
		t.Error("the course image went with it")
	}
	// Asking again is not an error: the image is gone, which is what was asked for.
	if err := client.RemoveImage(ctx, BuiltName(exam, build)); err != nil {
		t.Errorf("an image that is not there: %v", err)
	}
}
