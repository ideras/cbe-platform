package runner

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"exam-platform/shared/containerfile"
)

// image.build (Appendix E, Phase 7, decisions P7-3 to P7-9): an exam's own image, built from a Containerfile and its context on top of an
// approved course image. The build has network (D11) and runs as the Containerfile says; what comes out is checked before it is kept, and the
// containers made from it are made exactly as those of the course image are, with no network.

// Labels the runner puts on an image it built, and the places an exam's image is found by.
const (
	LabelBuildExam  = "io.cbe.exam"
	LabelBuildHash  = "io.cbe.build.hash"
	LabelBuildBase  = "io.cbe.base.digest"
	LabelBuildImage = "io.cbe.base.image"
	// LabelAgent is the label of the course image that holds the SHA-256 of the agent in it (images/README.md).
	LabelAgent = "io.cbe.agent.sha256"

	RoleVerify = "verify"
	// AgentPath is where every course image has the agent.
	AgentPath = "/usr/local/bin/cbe-agent"
	// DefaultBuildSeconds is how long a build may take when its request names no time; the runner's build_max_seconds is the most.
	maxBuildContextBytes = 22 << 20
	maxBuildContextFiles = 2000
	// maxLogBytes is the most of a build's log that is returned: the start, and the end (where the error is), with a note in between.
	maxLogBytes     = 1 << 20
	logHeadBytes    = 256 << 10
	verifyTimeout   = 60 * time.Second
	builtRepository = "localhost/cbe-exam/"
	pendingRepo     = "localhost/cbe-pending/"
)

// buildSecond is the unit of a build's timeout; a variable so that a test need not wait ten seconds to see one.
var buildSecond = time.Second

// hostCABundle is the certificate bundle the build lends to the Containerfile as ca.crt; a variable so that a test can point it elsewhere.
var hostCABundle = "/etc/ssl/certs/ca-certificates.crt"

// HostCABundle is the certificate bundle the build lends to a Containerfile as ca.crt (`cbe-portalctl image check` lends the same).
func HostCABundle() string { return hostCABundle }

var (
	buildHashPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
	// examTagPattern is what an exam's ID must be for its name to be part of an image's: image names are lowercase.
	examTagPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	// BuiltName matches the name image.inspect takes for an exam's built image: cbe-exam/<exam>:<build>.
	builtNamePattern = regexp.MustCompile(`^cbe-exam/([a-z0-9][a-z0-9_-]{0,63}):([0-9a-f]{16})$`)
)

// BuiltReference is the reference an exam's built image has in the runtime.
func BuiltReference(exam, build string) string { return builtRepository + exam + ":" + build }

// BuiltName is the name of an exam's built image as image.inspect takes it.
func BuiltName(exam, build string) string { return "cbe-exam/" + exam + ":" + build }

// BuildRequest is image.build: whose image, from which approved course image, and whether to build again what is already built.
type BuildRequest struct {
	Exam           string `json:"exam"`
	Image          string `json:"image"`
	Rebuild        bool   `json:"rebuild,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	// NoWarnings leaves the Containerfile checker's warnings out of the log and of the result (the exam says `image_warnings: off`). Its problems
	// are never left out.
	NoWarnings bool `json:"no_warnings,omitempty"`
}

// The ways a build can fail, in BuildResult.Failure.
const (
	FailContainerfile = "containerfile"
	FailBase          = "base"
	FailBuild         = "build"
	FailTimeout       = "timeout"
	FailVerify        = "verify"
	// FailPolicy is a build the server's administrator does not allow: custom bases are off, the registry is not allowed, or the agent to put in the image is not set.
	FailPolicy = "policy"
)

// BuildResult is what image.build returns, whatever way the build ended: a Containerfile that is refused, a step that fails or a build that
// takes too long are results, and the exam server decides what they mean for the exam.
type BuildResult struct {
	Exam string `json:"exam"`
	OK   bool   `json:"ok"`
	// Failure is one of the Fail… codes when OK is false, and Message says it in a sentence the proctor can read.
	Failure string `json:"failure,omitempty"`
	Message string `json:"message,omitempty"`
	// Cached says the image was there already, built from the same files on the same base, and nothing was built.
	Cached bool   `json:"cached,omitempty"`
	Hash   string `json:"hash,omitempty"`
	Tag    string `json:"tag,omitempty"`
	// ImageID is the runtime's ID of the image; BaseName is the course image and BaseDigest the digest of it that was built on.
	ImageID    string   `json:"image_id,omitempty"`
	BaseName   string   `json:"base_name"`
	BaseDigest string   `json:"base_digest,omitempty"`
	Log        string   `json:"log"`
	Warnings   []string `json:"warnings,omitempty"`
	DurationMS int64    `json:"duration_ms"`
}

// logBuffer keeps the first logHeadBytes of what is written to it and the last of the rest, so that a log of any length fits in maxLogBytes
// with the start of the build and its end, which is where the error is. The end is a ring, so a write costs what it is long.
type logBuffer struct {
	head []byte
	ring []byte
	// live, when it is set, is given everything written to the buffer as it is written (the stream of a build's log to whoever asked for it); a
	// write to it that fails is not the build's failure.
	live io.Writer
	// pos is where the next byte of the ring goes, and written how many bytes went to it in all.
	pos     int
	written int64
}

func newLogBuffer() *logBuffer { return &logBuffer{ring: make([]byte, maxLogBytes-logHeadBytes)} }

func (l *logBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if l.live != nil {
		_, _ = l.live.Write(p)
	}
	if room := logHeadBytes - len(l.head); room > 0 {
		take := min(room, len(p))
		l.head = append(l.head, p[:take]...)
		p = p[take:]
	}
	l.written += int64(len(p))
	if len(p) >= len(l.ring) {
		copy(l.ring, p[len(p)-len(l.ring):])
		l.pos = 0
		return n, nil
	}
	first := copy(l.ring[l.pos:], p)
	copy(l.ring, p[first:])
	l.pos = (l.pos + len(p)) % len(l.ring)
	return n, nil
}

func (l *logBuffer) String() string {
	text := string(l.head)
	switch {
	case l.written <= int64(len(l.ring)):
		text += string(l.ring[:l.written])
	default:
		text += fmt.Sprintf("\n[… %d bytes of the log are not kept: the start and the end of it are …]\n", l.written-int64(len(l.ring)))
		text += string(l.ring[l.pos:]) + string(l.ring[:l.pos])
	}
	return strings.ToValidUTF8(text, "�")
}

// repository returns a reference without its tag or digest.
func repository(ref string) string {
	if at := strings.Index(ref, "@"); at >= 0 {
		ref = ref[:at]
	}
	if colon := strings.LastIndex(ref, ":"); colon > strings.LastIndex(ref, "/") {
		ref = ref[:colon]
	}
	return ref
}

// baseDigest is the digest the runtime knows an image by: the one of its repository, else the first it has, else (an image made some other
// way) its own ID.
func baseDigest(ref string, info ImageInfo) string {
	repo := repository(ref)
	for _, d := range info.RepoDigests {
		if name, digest, ok := strings.Cut(d, "@"); ok && name == repo {
			return digest
		}
	}
	for _, d := range info.RepoDigests {
		if _, digest, ok := strings.Cut(d, "@"); ok {
			return digest
		}
	}
	return info.ID
}

// checkImage is what a container or a grading run needs to know about the image it will be made from: that the runtime has it, and that,
// when it is an exam's built image, it is the image built for that exam and not another's.
func (s *Service) checkImage(ctx context.Context, exam, build, reference string) error {
	info, err := s.rt.ImageInspect(ctx, reference)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: the runtime does not have image %s", ErrNotFound, reference)
	}
	if err != nil {
		return err
	}
	if build != "" && (info.Labels[LabelBuildExam] != exam || info.Labels[LabelBuildHash] != build) {
		return fmt.Errorf("%w: image %s was not built for this exam", ErrNotApproved, reference)
	}
	return nil
}

// CheckBuildContext checks the build context of an exam's image as the runner will take it: a tar archive that passes the rules of a starter
// bundle (links stay inside it, no device files) within the context's limits, with a file called Containerfile. It returns the Containerfile.
func CheckBuildContext(r io.Reader) (string, error) {
	_, _, text, err := readBuildContext(r)
	return text, err
}

// readBuildContext reads a build context as CheckBuildContext checks it, and returns it as it came, as sanitize wrote it, and its Containerfile.
func readBuildContext(r io.Reader) (raw, clean []byte, text string, err error) {
	raw, err = io.ReadAll(io.LimitReader(r, maxBuildContextBytes+1))
	if err != nil {
		return nil, nil, "", err
	}
	if len(raw) > maxBuildContextBytes {
		return nil, nil, "", badRequest("the build context holds more than %d MiB", maxBuildContextBytes>>20)
	}
	var out bytes.Buffer
	if _, _, err := sanitize(bytes.NewReader(raw), &out, sanitizeLimits{bytes: maxBuildContextBytes, files: maxBuildContextFiles, what: "build context"}, false); err != nil {
		return nil, nil, "", err
	}
	file, found := contextFile(out.Bytes(), "Containerfile")
	if !found {
		return nil, nil, "", badRequest("the build context has no file called Containerfile")
	}
	return raw, out.Bytes(), string(file), nil
}

// BuildImage is image.build. One build runs at a time; others wait. It returns when the build is over and everything it made but the image
// is removed, whatever way it ended.
func (s *Service) BuildImage(ctx context.Context, req BuildRequest, buildContext io.Reader) (BuildResult, error) {
	return s.BuildImageLive(ctx, req, buildContext, nil)
}

// BuildImageLive is BuildImage that also gives live, when it is not nil, what the build prints as it prints it: the base image and the digest
// the build is pinned to, every step, and what verification says (the result's Log is the same text, cut to its limit). Writes to live are
// made by the goroutine that builds, one at a time.
func (s *Service) BuildImageLive(ctx context.Context, req BuildRequest, buildContext io.Reader, live io.Writer) (BuildResult, error) {
	reference, seconds, err := s.checkBuildRequest(req)
	if err != nil {
		return BuildResult{}, err
	}
	// What goes in is read and checked before anything is made. The context is the exam author's: it is refused if it is not what the
	// compiler makes, and it must have a Containerfile.
	raw, clean, text, err := readBuildContext(buildContext)
	if err != nil {
		return BuildResult{}, err
	}
	rawSum := sha256.Sum256(raw)

	select {
	case s.buildSlot <- struct{}{}:
		defer func() { <-s.buildSlot }()
	case <-ctx.Done():
		return BuildResult{}, ctx.Err()
	}
	b := &imageBuild{s: s, req: req, log: newLogBuffer(), result: BuildResult{Exam: req.Exam, BaseName: req.Image}, started: time.Now(),
		text: text, clean: clean, size: len(raw), rawSum: rawSum[:], seconds: seconds}
	b.log.live = live
	if req.Image == "" { // an exam with a base of its own: ownbase.go
		return s.buildOwnBase(ctx, b)
	}
	return s.buildOnCourseImage(ctx, b, reference)
}

// checkBuildRequest checks what a build asks for, and returns the reference of its course image and how many seconds it may take.
func (s *Service) checkBuildRequest(req BuildRequest) (string, int, error) {
	reference, approved := s.cfg.Images[req.Image]
	own := req.Image == ""
	switch {
	case !examTagPattern.MatchString(req.Exam):
		return "", 0, badRequest("the exam of a build must be lowercase letters, digits, _ and -, at most 64")
	case !own && !approved:
		return "", 0, fmt.Errorf("%w: %q", ErrNotApproved, req.Image)
	}
	seconds := req.TimeoutSeconds
	if seconds == 0 {
		seconds = s.cfg.BuildMaxSeconds
	}
	if seconds < 10 || seconds > s.cfg.BuildMaxSeconds {
		return "", 0, badRequest("timeout_seconds must be 10 to %d", s.cfg.BuildMaxSeconds)
	}
	return reference, seconds, nil
}

// imageBuild is a build whose request and context were checked: what the context holds, the log, and the result so far.
type imageBuild struct {
	s       *Service
	req     BuildRequest
	log     *logBuffer
	result  BuildResult
	started time.Time
	// text is the Containerfile; clean is the context as sanitize wrote it, size how many bytes it was as it came and rawSum their SHA-256.
	text    string
	clean   []byte
	size    int
	rawSum  []byte
	seconds int
}

// finish ends the build: with a failure and its message, or well when code is "". It returns the build's result.
func (b *imageBuild) finish(code, message string) (BuildResult, error) {
	b.result.OK = code == ""
	b.result.Failure, b.result.Message = code, message
	if code != "" {
		fmt.Fprintf(b.log, "\n%s\n", message)
	}
	b.result.Log = b.log.String()
	b.result.DurationMS = time.Since(b.started).Milliseconds()
	b.s.logger.Info("image build ended", "exam", b.req.Exam, "ok", b.result.OK, "failure", code, "cached", b.result.Cached, "hash", b.result.Hash, "ms", b.result.DurationMS)
	return b.result, nil
}

// checkContainerfile writes the check's warnings to the log (unless the request leaves them out) and its problems, and says why the
// Containerfile is not accepted, or "" when it is.
func (b *imageBuild) checkContainerfile(check containerfile.Result) string {
	if !b.req.NoWarnings {
		for _, warning := range check.Warnings {
			fmt.Fprintf(b.log, "warning: Containerfile %s\n", warning)
		}
		b.result.Warnings = check.Warnings
	}
	if len(check.Problems) == 0 {
		return ""
	}
	for _, problem := range check.Problems {
		fmt.Fprintf(b.log, "Containerfile %s\n", problem)
	}
	return "the Containerfile is not accepted: " + strings.Join(check.Problems, "; ")
}

// cached names the build after a hash of key (the same files on the same base give the same image: the tag has the exam and the hash in
// it), and says whether the runtime has that image built already, which a rebuild does not take. from says what was the same.
func (b *imageBuild) cached(ctx context.Context, key, from string) bool {
	sum := sha256.Sum256([]byte(key))
	b.result.Hash = hex.EncodeToString(sum[:8])
	b.result.Tag = BuiltReference(b.req.Exam, b.result.Hash)
	existing, err := b.s.rt.ImageInspect(ctx, b.result.Tag)
	if err != nil || b.req.Rebuild || existing.Labels[LabelBuildExam] != b.req.Exam || existing.Labels[LabelBuildHash] != b.result.Hash {
		return false
	}
	b.result.Cached, b.result.ImageID = true, existing.ID
	fmt.Fprintf(b.log, "\nThe image %s is built already from these files %s: nothing was built.\n", b.result.Tag, from)
	return true
}

// keep checks what the build made under the name pending, with verify, which says what is wrong with it or "", and names it with the
// build's tag. verified is what the log says was checked.
func (b *imageBuild) keep(ctx context.Context, pending string, verify, verified func(built ImageInfo) string) (BuildResult, error) {
	built, err := b.s.rt.ImageInspect(ctx, pending)
	if errors.Is(err, ErrNotFound) {
		return b.finish(FailBuild, "the build ended without making an image")
	}
	if err != nil {
		return BuildResult{}, err
	}
	if message := verify(built); message != "" {
		return b.finish(FailVerify, message)
	}
	if err := b.s.rt.ImageTag(ctx, pending, b.result.Tag); err != nil {
		return BuildResult{}, fmt.Errorf("naming the image: %w", err)
	}
	b.result.ImageID = built.ID
	if existing, err := b.s.rt.ImageInspect(ctx, b.result.Tag); err == nil && existing.ID != built.ID {
		return BuildResult{}, fmt.Errorf("naming the image: %s is a different image", b.result.Tag)
	}
	fmt.Fprintf(b.log, "\nVerified: %s Tagged %s (image %s).\n", verified(built), b.result.Tag, built.ID)
	return b.finish("", "")
}

// buildOnCourseImage builds an exam's image on the course image it names, pinned to the digest of the one the runtime has.
func (s *Service) buildOnCourseImage(ctx context.Context, b *imageBuild, reference string) (BuildResult, error) {
	req := b.req
	// The course image, and the digest the build is pinned to.
	base, err := s.rt.ImageInspect(ctx, reference)
	if errors.Is(err, ErrNotFound) {
		return b.finish(FailBase, fmt.Sprintf("this server does not have the course image %s: ask whoever runs it to build it", req.Image))
	}
	if err != nil {
		return BuildResult{}, err
	}
	digest := baseDigest(reference, base)
	b.result.BaseDigest = digest
	check := containerfile.Check(b.text, req.Image)
	pinnedBy := "pinned by this build to the image the server has"
	if check.Digest != "" {
		pinnedBy = "pinned by the Containerfile"
	}
	fmt.Fprintf(b.log, "Base image: %s is %s\n            digest %s (%s)\n", req.Image, reference, digest, pinnedBy)
	fmt.Fprintf(b.log, "Build context: %d bytes, sha256:%s\n", b.size, hex.EncodeToString(b.rawSum))
	if problems := b.checkContainerfile(check); problems != "" {
		return b.finish(FailContainerfile, problems)
	}
	if check.Digest != "" && check.Digest != digest {
		return b.finish(FailBase, fmt.Sprintf("the Containerfile builds on %s@%s, but the %s of this server is %s: write the FROM without a digest to take this server's image, or the digest of this one", req.Image, check.Digest, req.Image, digest))
	}
	if b.cached(ctx, "cbe-exam-image/1\n"+digest+"\n"+hex.EncodeToString(b.rawSum), "on this base") {
		return b.finish("", "")
	}
	return s.buildPinned(ctx, b, base, reference, digest, check.Stages)
}

// buildPinned builds the context with the Containerfile pinned to the digest, and the host's certificate bundle lent as ca.crt (the course
// image has none: a step that reaches an HTTPS archive mounts it, as images/cpp20/Containerfile does, and it is not in the image). What the
// build made is checked before it is kept.
func (s *Service) buildPinned(ctx context.Context, b *imageBuild, base ImageInfo, reference, digest string, stages int) (BuildResult, error) {
	req := b.req
	pinned, err := containerfile.Pin(b.text, req.Image, repository(reference)+"@"+digest)
	if err != nil {
		return b.finish(FailContainerfile, "the Containerfile is not accepted: "+err.Error())
	}
	packed, err := repack(b.clean, pinned)
	if err != nil {
		return BuildResult{}, err
	}
	pending := pendingRepo + req.Exam + ":" + b.result.Hash
	_ = s.rt.ImageRemove(ctx, pending)
	defer func() {
		bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = s.rt.ImageRemove(bg, pending)
	}()
	fmt.Fprintf(b.log, "\nBuilding %s\n\n", b.result.Tag)
	building, stop := context.WithTimeout(ctx, time.Duration(b.seconds)*buildSecond)
	err = s.rt.ImageBuild(building, ImageBuildSpec{Tag: pending, NoCache: req.Rebuild, MemoryBytes: int64(s.cfg.BuildMemoryMB) << 20, Labels: map[string]string{
		LabelBuildExam: req.Exam, LabelBuildHash: b.result.Hash, LabelBuildBase: digest, LabelBuildImage: req.Image}}, packed, b.log)
	stop()
	switch {
	case err == nil:
	case ctx.Err() != nil:
		s.removeWorkingContainers(reference, stages)
		return BuildResult{}, ctx.Err()
	case errors.Is(err, context.DeadlineExceeded):
		s.removeWorkingContainers(reference, stages)
		return b.finish(FailTimeout, fmt.Sprintf("the build did not end in %d seconds and was stopped", b.seconds))
	case errors.Is(err, ErrBuildFailed):
		return b.finish(FailBuild, strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrBuildFailed.Error()+": ")))
	default:
		return BuildResult{}, err
	}
	return b.keep(ctx, pending, func(built ImageInfo) string { return s.verifyImage(ctx, req, base, built, pending) },
		func(built ImageInfo) string {
			return fmt.Sprintf("made from %s, user %s, the agent is the course image's.", req.Image, built.User)
		})
}

// verifyImage says what is wrong with a built image, or "" when it is what the course image's contract needs (decision P7-8): it is made from
// the course image, its user, entrypoint, command and working folder are the course image's, and the agent in it is the course image's agent.
func (s *Service) verifyImage(ctx context.Context, req BuildRequest, base, built ImageInfo, ref string) string {
	if len(base.Layers) == 0 || len(built.Layers) < len(base.Layers) || !slices.Equal(built.Layers[:len(base.Layers)], base.Layers) {
		return fmt.Sprintf("the image is not made from the course image %s: its first layers are not that image's (a build must start from %s and add to it)", req.Image, req.Image)
	}
	if built.User != base.User {
		return fmt.Sprintf("the build changed the user of the image to %q, and it must stay %q: end the Containerfile with USER %s", built.User, base.User, base.User)
	}
	if !slices.Equal(built.Entrypoint, base.Entrypoint) {
		return fmt.Sprintf("the build changed the entrypoint of the image to %q, and it must stay %q: the agent is what runs in a student's container", built.Entrypoint, base.Entrypoint)
	}
	if !slices.Equal(built.Cmd, base.Cmd) {
		return fmt.Sprintf("the build changed the command of the image to %q, and it must stay %q", built.Cmd, base.Cmd)
	}
	if built.WorkDir != base.WorkDir {
		return fmt.Sprintf("the build changed the working folder of the image to %q, and it must stay %q", built.WorkDir, base.WorkDir)
	}
	want := base.Labels[LabelAgent]
	if want == "" {
		return "" // a course image without the agent's label is not one this check can say more about
	}
	if built.Labels[LabelAgent] != want {
		return fmt.Sprintf("the build changed the label %s, which says which agent the image holds", LabelAgent)
	}
	got, err := s.agentHash(ctx, req.Exam, built, ref)
	if err != nil {
		return "the agent in the image could not be checked: " + err.Error()
	}
	if got != want {
		return fmt.Sprintf("the file %s of the image is not the course image's agent (sha256 %s, and it must be %s): a build must not replace it", AgentPath, got, want)
	}
	return ""
}

// agentHash hashes the agent in an image, in a container made as a student's is (no network, a read-only root, no capabilities) that runs
// sha256sum instead of the agent, and is removed after.
func (s *Service) agentHash(ctx context.Context, exam string, image ImageInfo, ref string) (string, error) {
	out, code, err := s.runChecker(ctx, exam, image, ref, []string{"/usr/bin/sha256sum"}, []string{AgentPath})
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("sha256sum ended with code %d: %s", code, strings.TrimSpace(string(out.Stderr)))
	}
	fields := strings.Fields(string(out.Stdout))
	if len(fields) == 0 || len(fields[0]) != 64 {
		return "", fmt.Errorf("sha256sum printed %q", strings.TrimSpace(string(out.Stdout)))
	}
	return fields[0], nil
}

// runChecker runs a program in a container made from an image the way a student's is made (no network, a read-only root, no capabilities, the
// student user), in place of the image's own entrypoint, waits for it, and returns what it printed and its status. The container is removed after.
func (s *Service) runChecker(ctx context.Context, exam string, image ImageInfo, ref string, entrypoint, cmd []string) (Output, int, error) {
	spec := hardened(s.cfg, Resources{CPU: 1, MemoryMB: 256, DiskMB: 1}, ref)
	id := strings.TrimPrefix(image.ID, "sha256:")
	spec.Name = "cbe-verify-" + exam + "-" + id[:min(12, len(id))]
	spec.Labels = map[string]string{LabelRole: RoleVerify, LabelExam: exam}
	spec.Entrypoint = entrypoint
	spec.Cmd = cmd
	bg := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 30*time.Second)
	}
	_ = s.rt.Remove(ctx, spec.Name)
	if _, err := s.rt.Create(ctx, spec); err != nil {
		return Output{}, 0, fmt.Errorf("the checking container: %w", err)
	}
	defer func() {
		c, cancel := bg()
		defer cancel()
		_ = s.rt.Remove(c, spec.Name)
	}()
	collector, err := s.rt.Attach(ctx, spec.Name, 64<<10)
	if err != nil {
		return Output{}, 0, err
	}
	defer collector.Close()
	if err := s.rt.Start(ctx, spec.Name); err != nil {
		return Output{}, 0, err
	}
	running, stop := context.WithTimeout(ctx, verifyTimeout)
	code, err := s.rt.Wait(running, spec.Name)
	stop()
	if err != nil {
		c, cancel := bg()
		_ = s.rt.Stop(c, spec.Name, time.Second)
		cancel()
		return Output{}, 0, fmt.Errorf("it did not end: %w", err)
	}
	reading, stopReading := context.WithTimeout(ctx, 20*time.Second)
	out, _ := collector.Collect(reading)
	stopReading()
	return out, code, nil
}

// contextFile returns the contents of a regular file at the top of a tar archive.
func contextFile(archive []byte, name string) ([]byte, bool) {
	reader := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := reader.Next()
		if err != nil {
			return nil, false
		}
		if header.Typeflag == tar.TypeReg && strings.TrimPrefix(header.Name, "./") == name {
			data, err := io.ReadAll(io.LimitReader(reader, containerfile.MaxBytes+1))
			return data, err == nil
		}
	}
}

// repack is the build context a build is given: the exam's, with the Containerfile replaced by the pinned one and the host's certificate
// bundle added as ca.crt (when the host has one).
func repack(archive []byte, pinned string) (io.Reader, error) {
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	reader := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag == tar.TypeReg && header.Name == "Containerfile" {
			header.Size = int64(len(pinned))
			if err := writer.WriteHeader(header); err != nil {
				return nil, err
			}
			if _, err := io.WriteString(writer, pinned); err != nil {
				return nil, err
			}
			continue
		}
		if err := writer.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := io.Copy(writer, reader); err != nil {
			return nil, err
		}
	}
	if ca, err := os.ReadFile(hostCABundle); err == nil && len(ca) > 0 {
		if err := writer.WriteHeader(&tar.Header{Name: "ca.crt", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(ca)), ModTime: time.Unix(0, 0)}); err != nil {
			return nil, err
		}
		if _, err := writer.Write(ca); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return &out, nil
}

// workingContainerNames are the names the builder gives the working containers of a build on an image: the image's last name, "-working-container",
// and for the second stage on, "-1", "-2"... The builder removes them itself when a build ends, however it ends, except when the build is
// cancelled in the middle of a step (this runtime, Podman 4.9, leaves the stopped container of the step it cancelled).
func workingContainerNames(reference string, stages int) []string {
	base := repository(reference)
	if slash := strings.LastIndex(base, "/"); slash >= 0 {
		base = base[slash+1:]
	}
	names := []string{base + "-working-container"}
	for i := 1; i < stages; i++ {
		names = append(names, fmt.Sprintf("%s-working-container-%d", base, i))
	}
	return names
}

// removeWorkingContainers removes what a cancelled build left. The runtime does not list these containers (they are the builder's, not a
// student's), but removing one by its name works; one that is not there is not an error. The runner builds one image at a time, so what is
// there is what this build left. It returns how many were removed.
func (s *Service) removeWorkingContainers(reference string, stages int) int {
	bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	removed := 0
	for _, name := range workingContainerNames(reference, max(stages, 1)+1) {
		if err := s.rt.Remove(bg, name); err == nil {
			removed++
		}
	}
	if removed > 0 {
		s.logger.Info("working containers left by a cancelled build were removed", "image", reference, "count", removed)
	}
	return removed
}

// sweepVerifiers removes the checking containers a runner that stopped left.
func (s *Service) sweepVerifiers(ctx context.Context) int {
	list, err := s.rt.List(ctx, LabelRole, RoleVerify)
	if err != nil {
		return 0
	}
	removed := 0
	for _, c := range list {
		if err := s.rt.Remove(ctx, c.Name); err == nil || errors.Is(err, ErrNotFound) {
			removed++
		}
	}
	return removed
}

// imageStatusOfBuilt is image.inspect for the name of an exam's built image: it is "approved" when the runtime has an image of that name
// that was built for that exam, with that hash.
func (s *Service) imageStatusOfBuilt(ctx context.Context, name string, match []string) (ImageStatus, error) {
	status := ImageStatus{Name: name}
	exam, build := match[1], match[2]
	info, err := s.rt.ImageInspect(ctx, BuiltReference(exam, build))
	if errors.Is(err, ErrNotFound) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	status.Present, status.ID = true, info.ID
	status.Approved = info.Labels[LabelBuildExam] == exam && info.Labels[LabelBuildHash] == build
	return status, nil
}
