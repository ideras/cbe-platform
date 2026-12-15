// Package imagecheck is the validator of an exam's own base image (decision D-CB-5): it takes the image/ folder of a package on an author's computer and does
// what the runner does when the exam is published, with that computer's Podman: the Containerfile's rules, the author's build, the runner's finishing layer
// (the student account, the agent, no way up), the image's configuration and the agent's self test in a container run as a student's is. What it says is what
// the runner will say, without waiting for the server and without an exam to import.
package imagecheck

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"exam-platform/internal/runner"
	"exam-platform/shared/containerfile"
)

// Podman runs the container runtime's command with arguments (without its name: `build`, `image inspect`...), writing what it prints to stdout and stderr.
type Podman func(ctx context.Context, args []string, stdout, stderr io.Writer) error

// Command is a Podman that runs a program: ["podman"], or ["podman", "--root", "/tmp/x"] for a storage of its own.
func Command(prefix ...string) Podman {
	return func(ctx context.Context, args []string, stdout, stderr io.Writer) error {
		cmd := exec.CommandContext(ctx, prefix[0], append(append([]string{}, prefix[1:]...), args...)...)
		// Every path the runtime is given is absolute: where the program runs from is nobody's business (and another account may not be able to enter it).
		cmd.Dir = "/"
		cmd.Stdout, cmd.Stderr = stdout, stderr
		return cmd.Run()
	}
}

// Options say what to check and how.
type Options struct {
	// Dir is a package folder (its image/ folder is checked), an image folder, or the Containerfile itself.
	Dir string
	// Agent is the static cbe-agent the runner puts in every image it finishes (the installer puts it in INSTALL_DIR/bin). AgentFrom says where it was
	// found, for the output ("agent_binary in /opt/cbe-portal/etc/runner.json").
	Agent, AgentFrom string
	// Release is the release the agent should be ("v0.19.0") and ReleaseOf whose release that is ("the server installed here"): an agent that says it
	// is another is a warning. Empty or "dev": no comparison.
	Release, ReleaseOf string
	// Epoch is the date the images, and every file in them, are stamped with (a Containerfile that declares ARG SOURCE_DATE_EPOCH is given it too), so
	// that a build of the same files gives the same image. 0 is DefaultEpoch.
	Epoch int64
	// Reproducible builds everything twice from nothing and compares the two images: Result.Irreproducible says how they differ.
	Reproducible bool
	// Config holds the decisions of the server the exam is for (custom_base, base_registries): nil is no decision, every base allowed.
	Config *runner.Config
	// Podman is how the container runtime is run.
	Podman Podman
	// CABundle is the certificate bundle lent to the build as ca.crt, as the server does (empty: none).
	CABundle string
	// Rebuild builds without the cache. Keep leaves the two images in the storage, to look inside.
	Rebuild, Keep bool
	// Name keeps the image that is accepted, under the names Name:<its id> and Name:latest (`cbe-portalctl image install`): Name is a repository such as
	// localhost/cbe-course/nn-2026. Labels are put on the finished image. Without a Name, nothing is kept unless Keep is set.
	Name   string
	Labels map[string]string
	// Builder is the account the runtime builds as, when it is not the one this program runs as: root installs an image, and the runner's account
	// builds it. The folders of the builds are given to it, with the files in them. nil: this program's own account.
	Builder *Account
	// Out is where the progress goes, with what the builds print.
	Out io.Writer
	// chown gives a file to an account: os.Lchown, but in a test, which is not root.
	chown func(path string, uid, gid int) error
}

// Account is an account of this machine, by its numbers.
type Account struct{ UID, GID int }

// SelfCheck is one thing the agent's self test looked at.
type SelfCheck struct {
	Name   string
	OK     bool
	Detail string
}

// Result is what a check came to. Problem is why it failed (empty when it passed), and Checks are the agent's self test.
type Result struct {
	OK       bool
	Problem  string
	Warnings []string
	Checks   []SelfCheck
	// Image is the finished image (kept only with Options.Keep or Options.Name: with a Name, its Name:latest), ImageID its ID and Tags the names it was given.
	Image   string
	ImageID string
	Tags    []string
	// Irreproducible says how two builds from nothing differed (Options.Reproducible): empty when they gave the same image, or were not compared.
	Irreproducible string
}

// DefaultEpoch is the date the images are stamped with when nothing else is said: 2000-01-01, as the course images always were.
const DefaultEpoch = 946684800

// Check does it. An error is something that stopped the check (no Podman, no agent, no folder); an image that is not accepted is a Result with a Problem.
func Check(ctx context.Context, o Options) (Result, error) {
	k := &checker{ctx: ctx, o: o, out: o.Out}
	if k.out == nil {
		k.out = io.Discard
	}
	folder, file, err := Locate(o.Dir)
	if err != nil {
		return Result{}, err
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return Result{}, err
	}
	k.text = string(text)
	k.say("Checking %s", file)

	// 1. The Containerfile's rules, which need no runtime.
	if problem := k.rules(); problem != "" {
		return fail(k.result, problem), nil
	}
	// 2. The administrator's decisions, when this computer knows them.
	if problem := k.decisions(); problem != "" {
		return fail(k.result, problem), nil
	}
	// 3. The agent, which goes in the image last: looked at before anything is built. And the container runtime, which builds it.
	if err := k.readAgent(); err != nil {
		return Result{}, err
	}
	if err := k.askRuntime(); err != nil {
		return Result{}, err
	}

	// 4. The author's build and the runner's, in a folder of their own.
	work, err := os.MkdirTemp("", "cbe-image-check-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(work)
	if err := k.nameImages(); err != nil {
		return Result{}, err
	}
	defer k.cleanUp()
	if err := k.contexts(work, folder); err != nil {
		return Result{}, err
	}
	if err := k.giveToBuilder(work); err != nil {
		return Result{}, fmt.Errorf("giving the folders of the build to the account that builds: %w", err)
	}
	k.buildArgs()
	if problem := k.buildBoth(o.Rebuild || o.Reproducible, o.Reproducible); problem != "" {
		return fail(k.result, problem), nil
	}
	if o.Keep {
		k.result.Image = k.finished
	}
	return k.checkBuilt()
}

// checker is one Check: what it is asked, what it has learnt, and what it has found so far.
type checker struct {
	ctx    context.Context
	o      Options
	out    io.Writer
	text   string // the Containerfile
	agent  Agent
	result Result
	// authors and finished are the names of the check's two images, and kept the name the finished one is kept under (Options.Name).
	authors, finished, kept string
	// context1 and context2 are the folders of the author's build and of the runner's, and authorBuild and finishing their arguments.
	context1, context2     string
	authorBuild, finishing []string
	// clampsDates says the runtime's builder dates an image with --source-date-epoch and --rewrite-timestamp (askRuntime).
	clampsDates bool
}

func (k *checker) say(format string, args ...any) { fmt.Fprintf(k.out, format+"\n", args...) }

func (k *checker) warn(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	k.result.Warnings = append(k.result.Warnings, text)
	k.say("  warning: %s", text)
}

// rules are the Containerfile's rules (step 1); a problem is why the Containerfile is not accepted.
func (k *checker) rules() string {
	rules := containerfile.Check(k.text, "")
	k.result.Warnings = rules.Warnings
	for _, warning := range rules.Warnings {
		k.say("  warning: Containerfile %s", warning)
	}
	if problems := append(rules.Problems, copiesTheAgent(k.text)...); len(problems) > 0 {
		for _, problem := range problems {
			k.say("  Containerfile %s", problem)
		}
		return "the Containerfile is not accepted: " + strings.Join(problems, "; ")
	}
	k.say("  rules       ok")
	return ""
}

// decisions are the administrator's (step 2): whether a base of the exam's own may be built, and from which registries.
func (k *checker) decisions() string {
	config := k.o.Config
	if config == nil {
		return ""
	}
	if !config.CustomBase {
		return "this server does not build images on a base of the exam's own (custom_base is off in its runner settings): the exam must name one of the approved course images"
	}
	for _, ref := range containerfile.References(k.text) {
		if !config.AllowsRegistry(ref.Registry) {
			return fmt.Sprintf("FROM %s (line %d): this server does not take images from %s; it allows %s", ref.Text, ref.Line, ref.Registry, strings.Join(config.BaseRegistries, ", "))
		}
	}
	k.say("  server      ok (custom_base on, registries: %s)", registriesText(config))
	return ""
}

// readAgent reads the agent (step 3), and says what it is.
func (k *checker) readAgent() error {
	agent, err := ReadAgent(k.ctx, k.o.Agent, runtime.GOARCH)
	if err != nil {
		return fmt.Errorf("the agent to put in the image: %w", err)
	}
	k.agent = agent
	agentVersion, from := agent.Version, ""
	if agentVersion == "" {
		agentVersion = "version not known"
	}
	if k.o.AgentFrom != "" {
		from = " (" + k.o.AgentFrom + ")"
	}
	k.say("  agent       ok: %s%s, %s, linux/%s, static, sha256 %s", k.o.Agent, from, agentVersion, agent.Arch, agent.Sum[:12])
	if agent.VersionProblem != "" {
		k.warn("the agent's version could not be asked (%s): the image is not labelled with it", agent.VersionProblem)
	}
	if agent.Version != "" && k.o.Release != "" && k.o.Release != "dev" && agent.Version != k.o.Release {
		k.warn("the agent is %s and %s is %s: a runner talks to the agents of its own release", agent.Version, k.o.ReleaseOf, k.o.Release)
	}
	return nil
}

// askRuntime asks the container runtime whether it answers, and which options its builder has to date an image. The options are looked for in its
// help, and not worked out from a version: they are the builder's (buildah 1.41, in Podman 5.6), and a distribution may have its own.
func (k *checker) askRuntime() error {
	if k.o.Podman == nil {
		k.o.Podman = Command("podman")
	}
	var version bytes.Buffer
	if err := k.o.Podman(k.ctx, []string{"version", "--format", "{{.Client.Version}}"}, &version, &version); err != nil {
		return fmt.Errorf("the container runtime does not answer (is podman installed, and does `podman info` work for this user?): %v %s", err, strings.TrimSpace(version.String()))
	}
	var help bytes.Buffer
	if err := k.o.Podman(k.ctx, []string{"build", "--help"}, &help, &help); err != nil {
		return fmt.Errorf("the container runtime does not say which options it builds with: %v %s", err, strings.TrimSpace(help.String()))
	}
	k.clampsDates = strings.Contains(help.String(), "--source-date-epoch") && strings.Contains(help.String(), "--rewrite-timestamp")
	return nil
}

// nameImages names the check's two images.
func (k *checker) nameImages() error {
	id := make([]byte, 5)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	k.authors = "localhost/cbe-check/" + hex.EncodeToString(id) + ":author"
	k.finished = "localhost/cbe-check/" + hex.EncodeToString(id) + ":finished"
	return nil
}

// cleanUp takes the check's images away, unless they are to be kept.
func (k *checker) cleanUp() {
	if k.o.Keep {
		return
	}
	var ignored bytes.Buffer
	if k.kept != "" {
		// The image has its names now: only the check's are taken off. (rmi --force would take with it the images that are made on the author's image: this one.)
		_ = k.o.Podman(context.Background(), []string{"untag", k.kept, k.finished}, &ignored, &ignored)
		_ = k.o.Podman(context.Background(), []string{"untag", k.authors, k.authors}, &ignored, &ignored)
		return
	}
	_ = k.o.Podman(context.Background(), []string{"rmi", "--force", k.finished, k.authors}, &ignored, &ignored)
}

// contexts make the folders of the two builds: the author's (the image folder, and the certificates lent to it) and the runner's, which
// finishes the image.
func (k *checker) contexts(work, folder string) error {
	k.context1 = filepath.Join(work, "author")
	// The files an administrator keeps private are root's in the image too: the student has to be able to read them there.
	if err := copyTree(folder, k.context1, k.o.Builder != nil); err != nil {
		return err
	}
	if k.o.CABundle != "" {
		if ca, err := os.ReadFile(k.o.CABundle); err == nil && len(ca) > 0 {
			if err := os.WriteFile(filepath.Join(k.context1, "ca.crt"), ca, 0o644); err != nil {
				return err
			}
		}
	}
	k.context2 = filepath.Join(work, "finish")
	if err := os.MkdirAll(k.context2, 0o755); err != nil {
		return err
	}
	for _, f := range runner.FinalizeFiles(k.authors, k.agent.Data) {
		if err := os.WriteFile(filepath.Join(k.context2, f.Name), f.Data, fs.FileMode(f.Mode)); err != nil {
			return err
		}
		_ = os.Chmod(filepath.Join(k.context2, f.Name), fs.FileMode(f.Mode))
	}
	return nil
}

// giveToBuilder gives the folder of the builds, and everything in it, to the account that builds. To read them is not enough: Podman opens a file that
// a RUN --mount=type=bind names for writing, though it is mounted read only (buildah 1.39, and the security updates of older ones), and an account
// cannot open root's. The files are given before the folders they are in, and the folder of them all, which only root can enter until then, last:
// the account finds nothing it could change under the hands of root.
func (k *checker) giveToBuilder(work string) error {
	if k.o.Builder == nil {
		return nil
	}
	chown := k.o.chown
	if chown == nil {
		chown = os.Lchown
	}
	var paths []string
	if err := filepath.WalkDir(work, func(path string, _ fs.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	}); err != nil {
		return err
	}
	slices.Reverse(paths) // a folder comes before what is in it
	for _, path := range paths {
		if err := chown(path, k.o.Builder.UID, k.o.Builder.GID); err != nil {
			return err
		}
	}
	return nil
}

// dates are the options that date the image of a build, and every file in it. declared says the Containerfile has ARG SOURCE_DATE_EPOCH, to be given
// the date as well. A builder that has --source-date-epoch gives it by itself, and refuses that ARG together with --timestamp.
func (k *checker) dates(stamp string, declared bool) []string {
	switch {
	case k.clampsDates:
		return []string{"--source-date-epoch", stamp, "--rewrite-timestamp"}
	case declared:
		return []string{"--timestamp", stamp, "--build-arg", "SOURCE_DATE_EPOCH=" + stamp}
	}
	return []string{"--timestamp", stamp}
}

// buildArgs are the arguments of the two builds. Every file of both builds, and the images themselves, have the same date, so that the same
// files give the same image.
func (k *checker) buildArgs() {
	epoch := k.o.Epoch
	if epoch == 0 {
		epoch = DefaultEpoch
	}
	stamp := strconv.FormatInt(epoch, 10)
	k.authorBuild = append([]string{"build", "--format", "docker"}, k.dates(stamp, declares(k.text, "SOURCE_DATE_EPOCH"))...)
	k.finishing = append([]string{"build", "--format", "docker"}, k.dates(stamp, false)...)
	labels := map[string]string{}
	if k.agent.Version != "" {
		labels[LabelAgentVersion] = k.agent.Version
	}
	for key, value := range k.o.Labels {
		labels[key] = value
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		k.finishing = append(k.finishing, "--label", key+"="+labels[key])
	}
}

// buildBoth makes the author's image and finishes it, and says what failed. fromNothing builds the author's image without the cache (--rebuild),
// and both builds when the finishing layer must be made again too (--reproducible).
func (k *checker) buildBoth(fromNothing, finishFromNothing bool) string {
	k.say("\nBuilding the Containerfile (the base is pulled the first time: this can take minutes)\n")
	build := append(append([]string{}, k.authorBuild...), "--tag", k.authors)
	if fromNothing {
		build = append(build, "--no-cache")
	}
	if err := k.o.Podman(k.ctx, append(build, k.context1), k.out, k.out); err != nil {
		return "the build of the Containerfile failed: " + err.Error() + " (the output above says which step)"
	}
	k.say("\nFinishing the image: the student account, no way up, the agent\n")
	finish := append(append([]string{}, k.finishing...), "--tag", k.finished)
	if finishFromNothing {
		finish = append(finish, "--no-cache")
	}
	if err := k.o.Podman(k.ctx, append(finish, k.context2), k.out, k.out); err != nil {
		return "the runner could not finish the image (the base has to be a Linux image with /bin/sh): " + err.Error()
	}
	return ""
}

// checkBuilt checks the finished image (steps 5 to 7), and names it when it is to be kept.
func (k *checker) checkBuilt() (Result, error) {
	// 5. What the finished image is.
	inspected, info, err := k.inspect("was built")
	if err != nil {
		return Result{}, err
	}
	if problem := runner.ImageConfigProblem(info, k.agent.Sum); problem != "" {
		return fail(k.result, problem), nil
	}
	k.say("  image       ok (user 1000:1000, the agent, no volume)")

	// 6. The agent's self test, in a container made as a student's is (internal/runner/policy.go, hardened).
	if problem := k.selfTest(); problem != "" {
		return fail(k.result, problem), nil
	}
	k.result.OK = true

	// 7. The same files, built again from nothing, must give the same image.
	if k.o.Reproducible {
		second, problem, err := k.reproduce(inspected, info)
		if err != nil {
			return Result{}, err
		}
		if problem != "" {
			return fail(k.result, problem), nil
		}
		info = second
	}

	if k.o.Name != "" {
		names := []string{k.o.Name + ":" + shortID(info.ID), k.o.Name + ":latest"}
		if err := k.o.Podman(k.ctx, append([]string{"tag", k.finished}, names...), k.out, k.out); err != nil {
			return Result{}, fmt.Errorf("naming the image: %w", err)
		}
		k.kept = names[0]
		k.result.Image, k.result.ImageID, k.result.Tags = names[1], info.ID, names
		k.say("  named       %s", strings.Join(names, ", "))
	}
	return k.result, nil
}

// inspect reads what the finished image is: what the runtime says of it, and what that means. what says which build made it, for the error.
func (k *checker) inspect(what string) ([]byte, runner.ImageInfo, error) {
	var inspected bytes.Buffer
	if err := k.o.Podman(k.ctx, []string{"image", "inspect", k.finished}, &inspected, io.Discard); err != nil {
		return nil, runner.ImageInfo{}, fmt.Errorf("the image that %s cannot be read: %w", what, err)
	}
	info, err := imageInfo(inspected.Bytes())
	if err != nil {
		return nil, runner.ImageInfo{}, err
	}
	return inspected.Bytes(), info, nil
}

// selfTest runs the agent's self test in a container made as a student's is, and says what it found; a problem is why the image does not
// keep the contract.
func (k *checker) selfTest() string {
	var report, stderr bytes.Buffer
	run := []string{"run", "--rm", "--user", "1000:1000", "--network", "none", "--read-only", "--cap-drop", "all", "--security-opt", "no-new-privileges",
		"--pids-limit", "256", "--memory", "256m", "--memory-swap", "256m", "--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
		"--workdir", runner.WorkPath, "--entrypoint", runner.AgentPath, k.finished, "-selftest"}
	runErr := k.o.Podman(k.ctx, run, &report, &stderr)
	var self runner.SelfTestReport
	if jsonErr := json.Unmarshal(report.Bytes(), &self); jsonErr != nil {
		detail := strings.TrimSpace(stderr.String() + report.String())
		if runErr != nil {
			detail = strings.TrimSpace(runErr.Error() + " " + detail)
		}
		return "the agent in the image did not run: " + detail + ". The image must be a Linux image the agent, a static program, can run in: it needs /proc"
	}
	k.say("")
	for _, c := range self.Checks {
		mark := "ok  "
		if !c.OK {
			mark = "FAIL"
		}
		k.result.Checks = append(k.result.Checks, SelfCheck{Name: c.Name, OK: c.OK, Detail: c.Detail})
		line := fmt.Sprintf("  self test   %s  %s", mark, c.Name)
		if !c.OK {
			line += ": " + c.Detail
		}
		k.say("%s", line)
	}
	if !self.OK {
		return "the image does not keep the contract of a workspace image: " + self.Failed()
	}
	return ""
}

// reproduce builds everything again from nothing and compares the image with the first one (inspected, info): what differs is in
// Result.Irreproducible. It says what the second image is; a problem is a second build that failed.
func (k *checker) reproduce(inspected []byte, info runner.ImageInfo) (runner.ImageInfo, string, error) {
	first := append([]byte{}, inspected...)
	k.say("\nBuilding everything again from nothing, to compare the two images\n")
	var ignored bytes.Buffer
	_ = k.o.Podman(k.ctx, []string{"rmi", "--force", k.finished, k.authors}, &ignored, &ignored)
	if problem := k.buildBoth(true, true); problem != "" {
		return info, "the second build from nothing: " + problem, nil
	}
	again, second, err := k.inspect("was built again")
	if err != nil {
		return info, "", err
	}
	k.say("")
	if second.ID == info.ID {
		k.say("  reproduced  ok: two builds from nothing gave the same image (%s)", shortID(info.ID))
	} else {
		k.result.Irreproducible = differences(first, again)
		k.say("  reproduced  NO: %s", k.result.Irreproducible)
	}
	return second, "", nil
}

func fail(r Result, problem string) Result {
	r.OK, r.Problem = false, problem
	return r
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// copiesTheAgent finds the lines that COPY or ADD a file called cbe-agent from the build's folder. There is none there: the runner adds the agent to
// every image after the Containerfile's last line (internal/runner/finalize.go), whether the server builds it or cbe-portalctl does (decision D-CB-9).
func copiesTheAgent(text string) []string {
	instructions, err := containerfile.Parse(text)
	if err != nil {
		return nil // the rules have said what is wrong
	}
	var problems []string
	for _, in := range instructions {
		if in.Command != "COPY" && in.Command != "ADD" || slices.ContainsFunc(in.Flags, func(flag string) bool { return flag == "--from" || strings.HasPrefix(flag, "--from=") }) {
			continue
		}
		words := copyWords(in.Args)
		for _, word := range words[:max(len(words)-1, 0)] { // the last word is where it goes
			if path.Base(word) == "cbe-agent" {
				problems = append(problems, fmt.Sprintf("line %d: %s %s: there is no cbe-agent in the build's folder: the runner adds the agent to every image after the last line of the Containerfile (%s), so take this line out", in.Line, in.Command, word, runner.AgentPath))
				break
			}
		}
	}
	return problems
}

// copyWords are the sources and the destination of a COPY or ADD, written as words or as a JSON list.
func copyWords(args string) []string {
	line, _, _ := strings.Cut(args, "\n") // a heredoc's body follows the first line
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "[") {
		var words []string
		if json.Unmarshal([]byte(line), &words) == nil {
			return words
		}
	}
	return strings.Fields(line)
}

// declares says whether the Containerfile has the ARG name.
func declares(text, name string) bool {
	instructions, err := containerfile.Parse(text)
	if err != nil {
		return false
	}
	for _, in := range instructions {
		if in.Command != "ARG" {
			continue
		}
		for _, word := range strings.Fields(in.Args) {
			if key, _, _ := strings.Cut(word, "="); key == name {
				return true
			}
		}
	}
	return false
}

// layer is a layer of an image and the step of the Containerfile that made it.
type layer struct{ digest, step string }

// layersOf reads the layers of an image from `podman image inspect`, each with the step that made it (the history's entries that made a layer are in
// the order of the layers).
func layersOf(inspected []byte) ([]layer, error) {
	var images []struct {
		RootFS struct {
			Layers []string `json:"Layers"`
		} `json:"RootFS"`
		History []struct {
			CreatedBy  string `json:"created_by"`
			EmptyLayer bool   `json:"empty_layer"`
		} `json:"History"`
	}
	if err := json.Unmarshal(inspected, &images); err != nil || len(images) != 1 {
		return nil, fmt.Errorf("the image's layers cannot be read: %v", err)
	}
	var steps []string
	for _, h := range images[0].History {
		if !h.EmptyLayer {
			steps = append(steps, h.CreatedBy)
		}
	}
	layers := make([]layer, len(images[0].RootFS.Layers))
	for i, digest := range images[0].RootFS.Layers {
		layers[i] = layer{digest: digest, step: "a step the image does not name"}
		if len(steps) == len(layers) {
			layers[i].step = stepText(steps[i])
		}
	}
	return layers, nil
}

// stepText is a step of an image's history as it is shown: the Containerfile's words, on one line, not too long.
func stepText(createdBy string) string {
	text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(createdBy), "/bin/sh -c"))
	text = strings.TrimSpace(strings.TrimPrefix(text, "#(nop)"))
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 70 {
		text = text[:70] + "…"
	}
	return text
}

// differences says where two images built from the same files differ: the layers that are not the same, with the step that made each.
func differences(first, second []byte) string {
	a, errA := layersOf(first)
	b, errB := layersOf(second)
	switch {
	case errA != nil || errB != nil:
		return "the two builds from nothing gave different images (their layers could not be read to say where)"
	case len(a) != len(b):
		return fmt.Sprintf("the two builds from nothing gave images of %d and %d layers", len(a), len(b))
	}
	var differ []string
	for i := range a {
		if a[i].digest != b[i].digest {
			differ = append(differ, fmt.Sprintf("layer %d of %d (%s)", i+1, len(a), a[i].step))
		}
	}
	if len(differ) == 0 {
		return "the two builds from nothing have the same layers and different configurations (a date or a label that changes with every build)"
	}
	return "the two builds from nothing differ in " + strings.Join(differ, ", ") + ": something in that step changes with every build (a date, a log, a download that is not pinned)"
}

func registriesText(c *runner.Config) string {
	if len(c.BaseRegistries) == 0 {
		return "any"
	}
	return strings.Join(c.BaseRegistries, ", ")
}

// Locate finds the folder of the build context and its Containerfile: a package folder (image/Containerfile), an image folder, or the file itself.
func Locate(dir string) (folder, file string, err error) {
	if dir == "" {
		return "", "", errors.New("name the package folder, its image/ folder or the Containerfile")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		if filepath.Base(dir) != "Containerfile" {
			return "", "", fmt.Errorf("%s is not a folder, and not a file called Containerfile", dir)
		}
		return filepath.Dir(dir), dir, nil
	}
	for _, candidate := range []string{filepath.Join(dir, "image"), dir} {
		if file := filepath.Join(candidate, "Containerfile"); fileExists(file) {
			return candidate, file, nil
		}
	}
	return "", "", fmt.Errorf("%s has no image/Containerfile and no Containerfile (a Containerfile is not called Dockerfile here)", dir)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// copyTree copies the regular files and folders of a build context. A link is refused, as the server's compiler refuses it: what the build sees must be
// what the package holds.
func copyTree(from, to string, readable bool) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			perm := info.Mode().Perm()
			if readable {
				perm |= 0o044
			}
			return os.WriteFile(target, data, perm)
		}
		return fmt.Errorf("%s is not a regular file or folder: a build context holds no links", path)
	})
}

// imageInfo reads the configuration of an image from `podman image inspect`.
func imageInfo(inspected []byte) (runner.ImageInfo, error) {
	var images []struct {
		ID     string `json:"Id"`
		Config struct {
			User       string              `json:"User"`
			Entrypoint any                 `json:"Entrypoint"`
			WorkingDir string              `json:"WorkingDir"`
			Labels     map[string]string   `json:"Labels"`
			Volumes    map[string]struct{} `json:"Volumes"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(inspected, &images); err != nil || len(images) != 1 {
		return runner.ImageInfo{}, fmt.Errorf("the image that was built cannot be read: %v", err)
	}
	c := images[0].Config
	info := runner.ImageInfo{ID: images[0].ID, User: c.User, WorkDir: c.WorkingDir, Labels: c.Labels}
	switch entry := c.Entrypoint.(type) {
	case string:
		info.Entrypoint = []string{entry}
	case []any:
		for _, part := range entry {
			info.Entrypoint = append(info.Entrypoint, fmt.Sprint(part))
		}
	}
	for volume := range c.Volumes {
		info.Volumes = append(info.Volumes, volume)
	}
	sort.Strings(info.Volumes)
	return info, nil
}
