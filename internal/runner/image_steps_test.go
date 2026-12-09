package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// imageFaults is the fake runtime with an image call made to fail: ImageInspect of a reference that starts with a prefix of inspect,
// and ImageTag with tagErr, or doing nothing when noTag is set.
type imageFaults struct {
	Runtime
	inspect map[string]error
	tagErr  error
	noTag   bool
}

func (f *imageFaults) ImageInspect(ctx context.Context, ref string) (ImageInfo, error) {
	for prefix, err := range f.inspect {
		if strings.HasPrefix(ref, prefix) {
			return ImageInfo{}, err
		}
	}
	return f.Runtime.ImageInspect(ctx, ref)
}

func (f *imageFaults) ImageTag(ctx context.Context, ref, tag string) error {
	if f.tagErr != nil {
		return f.tagErr
	}
	if f.noTag {
		return nil
	}
	return f.Runtime.ImageTag(ctx, ref, tag)
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("the connection was reset") }

var errRuntime = errors.New("the runtime gave up")

// A build on a course image that the runner cannot go on with is an error, not a result: a context that cannot be read, a course
// image or a built image the runtime cannot say anything about, a build that fails for another reason than its steps, a request
// that ends while it waits for its turn.
func TestABuildTheRunnerCannotGoOnWithIsAnError(t *testing.T) {
	r := newRig(t)
	if _, err := r.svc.BuildImage(context.Background(), r.buildRequest(), brokenReader{}); err == nil || !strings.Contains(err.Error(), "reset") {
		t.Errorf("a context that cannot be read: %v", err)
	}
	r.svc.rt = &imageFaults{Runtime: r.rt, inspect: map[string]error{r.cfg.Images["cbe/cpp20"]: errRuntime}}
	if _, err := r.build(t, plainContainerfile, nil); !errors.Is(err, errRuntime) {
		t.Errorf("a course image the runtime cannot inspect: %v", err)
	}
	r.svc.rt = &imageFaults{Runtime: r.rt, inspect: map[string]error{pendingRepo: errRuntime}}
	if _, err := r.build(t, plainContainerfile, nil); !errors.Is(err, errRuntime) {
		t.Errorf("a built image the runtime cannot inspect: %v", err)
	}
	r.svc.rt = r.rt
	r.rt.build = func(context.Context, ImageBuildSpec, []byte, io.Writer) error { return errRuntime }
	if _, err := r.build(t, plainContainerfile, nil); !errors.Is(err, errRuntime) {
		t.Errorf("a build that fails outside its steps: %v", err)
	}
	r.svc.buildSlot <- struct{}{}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.svc.BuildImage(ended, r.buildRequest(), bytes.NewReader(archive(t, map[string]string{"Containerfile": plainContainerfile}))); !errors.Is(err, context.Canceled) {
		t.Errorf("a request that ends while it waits: %v", err)
	}
	<-r.svc.buildSlot
}

// A build that made no image fails, and one whose image cannot be named, or whose name is another image's, is an error; on a course
// image and on a base of the exam's own alike.
func TestABuiltImageThatIsNotThereOrCannotBeNamedIsNotKept(t *testing.T) {
	kinds := map[string]struct {
		rig   func(*testing.T) *rig
		build func(*rig, *testing.T) (BuildResult, error)
	}{
		"course image": {func(t *testing.T) *rig { return newRig(t) }, func(r *rig, t *testing.T) (BuildResult, error) { return r.build(t, plainContainerfile, nil) }},
		"own base": {func(t *testing.T) *rig { r, _ := ownBaseRig(t, nil); return r }, func(r *rig, t *testing.T) (BuildResult, error) {
			return r.buildOwn(t, pythonContainerfile, nil)
		}},
	}
	for kind, k := range kinds {
		t.Run(kind, func(t *testing.T) {
			r := k.rig(t)
			good := r.rt.build
			// The last build step says it ended well, and made nothing.
			r.rt.build = func(ctx context.Context, spec ImageBuildSpec, data []byte, log io.Writer) error {
				if _, finishing := contextOf(t, data)["cbe-finalize.sh"]; finishing || kind == "course image" {
					return nil
				}
				return good(ctx, spec, data, log)
			}
			if result, err := k.build(r, t); err != nil || result.OK || result.Failure != FailBuild || result.Message != "the build ended without making an image" {
				t.Errorf("no image: %+v %v", result, err)
			}
			r.rt.build = good
			r.svc.rt = &imageFaults{Runtime: r.rt, tagErr: errRuntime}
			if _, err := k.build(r, t); !errors.Is(err, errRuntime) || !strings.Contains(err.Error(), "naming the image") {
				t.Errorf("a name that cannot be given: %v", err)
			}
			// The name the build gives is another image's (one the build does not take as its own), and naming does nothing.
			r.svc.rt = r.rt
			built, err := k.build(r, t)
			if err != nil || !built.OK {
				t.Fatalf("a good build: %+v %v", built, err)
			}
			r.rt.addImage(built.Tag, ImageInfo{ID: "sha256:another", Labels: map[string]string{}})
			r.svc.rt = &imageFaults{Runtime: r.rt, noTag: true}
			result, err := k.build(r, t)
			if err == nil || !strings.Contains(err.Error(), "is a different image") {
				t.Errorf("a name that is another image's: %+v %v", result, err)
			}
		})
	}
}

// The digest of a base of the exam's own is recorded when the runtime has the base after the build.
func TestTheDigestOfABaseOfItsOwnIsRecorded(t *testing.T) {
	r, _ := ownBaseRig(t, nil)
	digest := "sha256:" + strings.Repeat("c", 64)
	r.rt.addImage(pythonBase, ImageInfo{ID: "sha256:python", RepoDigests: []string{"docker.io/library/python@" + digest}})
	result, err := r.buildOwn(t, pythonContainerfile, nil)
	if err != nil || !result.OK || result.BaseDigest == "" || !strings.Contains(result.Log, "The first base image is "+pythonBase+", digest "+result.BaseDigest) {
		t.Fatalf("%+v %v", result, err)
	}
}
