//go:build linux

package workspacetest

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"exam-platform/internal/runner"
)

// archive is a tar archive of the files, in the order given.
func archive(t *testing.T, files ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for i := 0; i < len(files); i += 2 {
		name, content := files[i], files[i+1]
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPauseAndUnpauseMoveOnlyAContainerInTheStateTheyStartFrom(t *testing.T) {
	r := New(t.TempDir())
	defer r.Close()
	ctx := context.Background()
	if _, err := r.Pause(ctx, "nobody"); !errors.Is(err, runner.ErrNotFound) {
		t.Fatalf("pausing a container that is not there: %v", err)
	}
	if _, err := r.Unpause(ctx, "nobody"); !errors.Is(err, runner.ErrNotFound) {
		t.Fatalf("unpausing a container that is not there: %v", err)
	}
	if _, err := r.Create(ctx, runner.CreateRequest{Session: "s1", Exam: "e1", Image: "cbe/cpp20"}); err != nil {
		t.Fatal(err)
	}
	state := func(what string, st runner.Status, err error, want string) {
		t.Helper()
		if err != nil || st.State != want || st.Session != "s1" {
			t.Fatalf("%s: %+v %v, want state %s", what, st, err, want)
		}
	}
	st, err := r.Pause(ctx, "s1")
	state("pausing a container that was only made", st, err, runner.StateCreated)
	st, err = r.Unpause(ctx, "s1")
	state("unpausing a container that was only made", st, err, runner.StateCreated)
	if _, err := r.Seed(ctx, "s1", bytes.NewReader(archive(t, "main.cpp", "int main() {}\n"))); err != nil {
		t.Fatal(err)
	}
	st, err = r.Start(ctx, "s1")
	state("starting", st, err, runner.StateRunning)
	st, err = r.Pause(ctx, "s1")
	state("pausing a running container", st, err, runner.StatePaused)
	st, err = r.Pause(ctx, "s1")
	state("pausing a paused container", st, err, runner.StatePaused)
	st, err = r.Unpause(ctx, "s1")
	state("unpausing a paused container", st, err, runner.StateRunning)
	if !st.Agent.Connected {
		t.Fatalf("the agent of a container that runs again: %+v", st.Agent)
	}
	st, err = r.Unpause(ctx, "s1")
	state("unpausing a running container", st, err, runner.StateRunning)
	want := []string{"pause nobody", "unpause nobody", "create s1", "pause s1", "unpause s1", "seed s1", "start s1", "pause s1", "pause s1", "unpause s1", "unpause s1"}
	if !reflect.DeepEqual(r.Calls, want) {
		t.Fatalf("calls %q, want %q", r.Calls, want)
	}
}

func TestTheDefaultBuildSaysWhatItCannotBuild(t *testing.T) {
	r := New(t.TempDir())
	defer r.Close()
	ctx := context.Background()
	approved := runner.BuildRequest{Exam: "e1", Image: "cbe/cpp20"}
	broken := errors.New("the pipe broke")
	for _, c := range []struct {
		name    string
		req     runner.BuildRequest
		context []byte
		want    error
		says    string
	}{
		{name: "not a tar archive", req: approved, context: []byte("not a tar archive"), want: runner.ErrBadRequest, says: "the build context is not a tar archive"},
		{name: "an image that is not approved", req: runner.BuildRequest{Exam: "e1", Image: "cbe/other"}, context: archive(t, "Containerfile", "FROM cbe/other\n"), want: runner.ErrNotApproved, says: `"cbe/other"`},
		{name: "no Containerfile", req: approved, context: archive(t, "main.cpp", "int main() {}\n"), want: runner.ErrBadRequest, says: "the build context has no file called Containerfile"},
	} {
		_, err := r.BuildImage(ctx, c.req, bytes.NewReader(c.context), nil)
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %v saying %q", c.name, err, c.want, c.says)
		}
	}
	if _, err := r.BuildImage(ctx, approved, iotest.ErrReader(broken), nil); !errors.Is(err, broken) {
		t.Errorf("a context that cannot be read: %v", err)
	}
	if len(r.Builds) != 2 || r.BuildPeak != 1 || len(r.Built) != 0 {
		t.Fatalf("builds noted %d, peak %d, built %v: a build is noted once its context is read as an archive, and nothing was built", len(r.Builds), r.BuildPeak, r.Built)
	}
}

func TestTheDefaultBuildChecksTheContainerfileAndBuildsAContextOnce(t *testing.T) {
	r := New(t.TempDir())
	defer r.Close()
	ctx := context.Background()
	req := runner.BuildRequest{Exam: "e1", Image: "cbe/cpp20"}
	var logged strings.Builder
	onLog := func(text string) { logged.WriteString(text) }

	refused, err := r.BuildImage(ctx, req, bytes.NewReader(archive(t, "Containerfile", "FROM cbe/cpp20\nVOLUME /data\n")), onLog)
	if err != nil || refused.OK || refused.Failure != runner.FailContainerfile || refused.Exam != "e1" || refused.Hash != "" ||
		!strings.HasPrefix(refused.Message, "the Containerfile is not accepted: line 2: VOLUME is not allowed") {
		t.Fatalf("a Containerfile the checker refuses: %+v %v", refused, err)
	}
	if want := "Base image: cbe/cpp20 digest " + BaseDigest + "\n" + refused.Message + "\n"; refused.Log != want || logged.String() != want {
		t.Fatalf("the log of a refused build: %q, sent %q, want %q", refused.Log, logged.String(), want)
	}

	raw := archive(t, "Containerfile", "FROM cbe/cpp20\nRUN true\n", "data.txt", "1 2 3\n")
	sum := sha256.Sum256(append([]byte(BaseDigest), raw...))
	hash := hex.EncodeToString(sum[:8])
	tag := runner.BuiltReference("e1", hash)
	built := "Base image: cbe/cpp20 digest " + BaseDigest + "\nSTEP 1/1: FROM cbe/cpp20\nVerified. Tagged " + tag + "\n"
	cached := "Base image: cbe/cpp20 digest " + BaseDigest + "\nThe image " + tag + " is built already: nothing was built.\n"
	for _, c := range []struct {
		name    string
		rebuild bool
		cached  bool
		log     string
	}{
		{name: "the first build", log: built},
		{name: "the same context again", cached: true, log: cached},
		{name: "a rebuild of it", rebuild: true, log: built},
	} {
		logged.Reset()
		req.Rebuild = c.rebuild
		result, err := r.BuildImage(ctx, req, bytes.NewReader(raw), onLog)
		want := runner.BuildResult{Exam: "e1", OK: true, Cached: c.cached, Hash: hash, Tag: tag, ImageID: "sha256:fake" + hash, BaseName: "cbe/cpp20",
			BaseDigest: BaseDigest, Log: c.log}
		if err != nil || !reflect.DeepEqual(result, want) || logged.String() != c.log {
			t.Fatalf("%s: %+v %v, sent %q\nwant %+v", c.name, result, err, logged.String(), want)
		}
	}
	if r.Built[runner.BuiltName("e1", hash)] != "e1" || len(r.Built) != 1 {
		t.Fatalf("built %v", r.Built)
	}
}
