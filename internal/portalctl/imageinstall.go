package portalctl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"

	"exam-platform/internal/imagecheck"
	"exam-platform/internal/imagetest"
	"exam-platform/internal/runner"
)

// courseRepository is where the images this command installs are kept in the runner's storage: localhost/cbe-course/<name>:<id> and :latest.
const courseRepository = "localhost/cbe-course/"

// courseLabel is the label an installed image carries: the name it was installed as.
const courseLabel = "io.cbe.course"

// builderAccount is the account the runner's container runtime builds as, which is given the folders of a build that root writes. A runtime that is
// given (a test's) is this program's own account's: nil.
func builderAccount(env Env, l Layout) *imagecheck.Account {
	u, ok := env.Sys.Lookup(l.RunnerUser)
	if env.Podman != nil || !ok {
		return nil
	}
	return &imagecheck.Account{UID: u.UID, GID: u.GID}
}

// runnerPodman is the container runtime of the runner account, which is where the server's images are kept.
func runnerPodman(env Env, l Layout) (imagecheck.Podman, error) {
	if env.Podman != nil {
		return env.Podman, nil
	}
	u, ok := env.Sys.Lookup(l.RunnerUser)
	if !ok {
		return nil, fmt.Errorf("the account %s does not exist: this server has not been configured for workspace exams", l.RunnerUser)
	}
	return imagecheck.Command("runuser", "-u", l.RunnerUser, "--", "env", fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", u.UID),
		fmt.Sprintf("DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus", u.UID), "HOME="+u.Home, "podman"), nil
}

// readRunnerSettings reads the runner's settings as they are written (every key kept, for writing back) and as the runner reads them.
func readRunnerSettings(env Env, l Layout) (map[string]any, runner.Config, error) {
	data, err := env.Sys.ReadFile(l.RunnerConfig())
	if err != nil {
		return nil, runner.Config{}, fmt.Errorf("the runner's settings are not there (%s): run cbe-portalctl configure first", l.RunnerConfig())
	}
	settings := map[string]any{}
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, runner.Config{}, fmt.Errorf("%s is not JSON (%v): put it right first", l.RunnerConfig(), err)
	}
	cfg, err := runner.ParseConfig(data, l.RunnerConfig())
	if err != nil {
		return nil, runner.Config{}, err
	}
	return settings, cfg, nil
}

// serverForImages is what `image install` and `image list` need: the saved configuration of a server that serves workspace exams, and root.
func serverForImages(env Env) (*Ctx, error) {
	c, err := savedLayout(env)
	if err != nil {
		return nil, err
	}
	if !env.Sys.IsRoot() {
		return nil, fmt.Errorf("run it as root (sudo): the images are kept in the storage of the account %s", c.L.RunnerUser)
	}
	if !c.L.Workspace {
		return nil, fmt.Errorf("this server does not serve workspace exams (WORKSPACE_ENABLED=no): there is no runner to keep images for")
	}
	return c, nil
}

func imageInstall(args []string, env Env) int {
	fs := newFlags("image install", env)
	agent := fs.String("agent", "", "the static cbe-agent `FILE` to put in the image (default: the server's agent_binary, else the cbe-agent next to this program)")
	replace := fs.Bool("replace", false, "build NAME again although it is installed, and use the new image from now on")
	restart := fs.Bool("restart", false, "when the new name needs it, restart the services as cbe-portalctl restart does (refused while students are working)")
	test := fs.Bool("test", false, "once it is installed, try it in a student's workspace as image test does, with the checks file of DIR")
	rest, code, ok := parseArgs(fs, args, env)
	if !ok {
		return code
	}
	if len(rest) != 2 {
		return usageError(env, "image install", "it takes a NAME and a DIR")
	}
	name, dir := rest[0], rest[1]
	if !runner.ValidImageName(name) {
		fmt.Fprintf(env.Stderr, "error: %q is not the name of a course image: lower case words joined by / . _ or - (cbe/cpp20, nn-2026), with no tag\n", name)
		return 2
	}
	in, err := newCourseInstall(env, name, *replace, *test, *restart)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	options, checks, err := in.options(dir, *agent, *test)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	result, err := imagecheck.Check(ctx, options)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	if !result.OK {
		fmt.Fprintf(env.Stdout, "\nNOT INSTALLED: %s\n", result.Problem)
		return 1
	}
	if err := in.approve(); err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	if code, done := in.announce(result.ImageID, *restart); done {
		return code
	}
	if !*test {
		return 0
	}
	fmt.Fprintln(env.Stdout)
	return testImage(ctx, env, in.cfg, name, checks)
}

// courseInstall is one image install: the image's name, and the runner's settings it is to be approved in.
type courseInstall struct {
	env       Env
	c         *Ctx
	name      string
	settings  map[string]any
	cfg       runner.Config
	images    map[string]any
	reference string
	// previous is what the name was approved as, when it was (installed); changed says the settings are to name another image.
	previous           string
	installed, changed bool
}

// newCourseInstall reads the runner's settings, and says whether the name can be installed as it was asked.
func newCourseInstall(env Env, name string, replace, test, restart bool) (*courseInstall, error) {
	c, err := serverForImages(env)
	if err != nil {
		return nil, err
	}
	settings, cfg, err := readRunnerSettings(env, c.L)
	if err != nil {
		return nil, err
	}
	in := &courseInstall{env: env, c: c, name: name, settings: settings, cfg: cfg, reference: courseRepository + name + ":latest"}
	in.images, _ = settings["images"].(map[string]any)
	if in.images == nil {
		in.images = map[string]any{}
	}
	in.previous, in.installed = in.images[name].(string)
	if in.installed && !replace {
		podman, err := runnerPodman(env, c.L)
		if err != nil {
			return nil, err
		}
		// An approved name whose image is not there (cbe/cpp20 on a new server) has nothing to replace. A runtime that does not answer looks the
		// same here, and stops the check before anything is built.
		if _, present := imageState(podman, name, in.previous); present {
			return nil, fmt.Errorf("%s is approved already (%s): --replace builds it again, and the workspaces created from then on use the new image", name, in.previous)
		}
	}
	in.changed = !in.installed || in.previous != in.reference
	if test && in.changed && !restart {
		return nil, fmt.Errorf("--test tries %s in a workspace, and the runner makes workspaces only of the names it approved when it started: add --restart, which makes it read the new name", name)
	}
	return in, nil
}

// options are how the image is built and checked; checks are the course's own, read now when the image is to be tested: a mistake in them
// is said before a build of many minutes, not after.
func (in *courseInstall) options(dir, agent string, test bool) (imagecheck.Options, []imagetest.Check, error) {
	l := in.c.L
	podman, err := runnerPodman(in.env, l)
	if err != nil {
		return imagecheck.Options{}, nil, err
	}
	// Building an image for a class is the administrator's own act: custom_base is about what an exam brings, so it does not apply; base_registries does.
	in.cfg.CustomBase = true
	folder, _, err := imagecheck.Locate(dir)
	if err != nil {
		return imagecheck.Options{}, nil, err
	}
	var checks []imagetest.Check
	if test {
		if checks, _, err = imagetest.ReadChecks(folder); err != nil {
			return imagecheck.Options{}, nil, err
		}
	}
	file, from, err := agentFor(in.env, agent, in.cfg.AgentBinary, l.RunnerConfig())
	if err != nil {
		return imagecheck.Options{}, nil, err
	}
	options := imagecheck.Options{
		Dir: dir, Agent: file, AgentFrom: from, Config: &in.cfg, Podman: podman, Builder: builderAccount(in.env, l), Out: in.env.Stdout, Epoch: epochFromEnvironment(),
		Name: courseRepository + in.name, Labels: map[string]string{courseLabel: in.name},
	}
	options.Release, options.ReleaseOf = releaseHere(in.env, l.Install)
	if _, err := os.Stat(runner.HostCABundle()); err == nil {
		options.CABundle = runner.HostCABundle()
	}
	return options, checks, nil
}

// approve writes the name into the runner's settings, when they are to name another image.
func (in *courseInstall) approve() error {
	if !in.changed {
		return nil
	}
	in.images[in.name] = in.reference
	in.settings["images"] = in.images
	out, err := json.MarshalIndent(in.settings, "", "  ")
	if err != nil {
		return err
	}
	if err := in.env.Sys.WriteFile(in.c.L.RunnerConfig(), append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("the image is built (%s), and the runner's settings could not be written: %v", in.reference, err)
	}
	return nil
}

// announce says what was installed and, when the runner must read the new name, restarts it if it was asked to. done says the command ends
// here, with code.
func (in *courseInstall) announce(imageID string, restart bool) (code int, done bool) {
	env := in.env
	fmt.Fprintf(env.Stdout, "\nInstalled %s: %s (image %s).\n", in.name, in.reference, imageID)
	if in.installed && in.previous != in.reference {
		fmt.Fprintf(env.Stdout, "It was %s before.\n", in.previous)
	}
	switch {
	case !in.changed:
		fmt.Fprintf(env.Stdout, "The runner uses the new image for the workspaces created from now on; no restart is needed. Students already working keep the container they have.\n")
	case !restart:
		// --test was refused before the build: the runner could not make a workspace of the new name.
		fmt.Fprintf(env.Stdout, "The runner reads its settings when it starts: run `cbe-portalctl restart` when no class is working (or say --restart next time), and exams can say `image: %s`.\n", in.name)
		return 0, true
	default:
		if err := Restart(in.c, false); err != nil {
			fmt.Fprintf(env.Stderr, "error: the image is installed, and the runner was not restarted: %v\n(run `cbe-portalctl restart` when it can be)\n", err)
			return 1, true
		}
		fmt.Fprintf(env.Stdout, "The runner was restarted: exams can say `image: %s`.\n", in.name)
	}
	return 0, false
}

func imageList(args []string, env Env) int {
	if code, ok := noOperands(newFlags("image list", env), args, env); !ok {
		return code
	}
	c, err := serverForImages(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	_, cfg, err := readRunnerSettings(env, c.L)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	podman, err := runnerPodman(env, c.L)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	if len(cfg.Images) == 0 {
		fmt.Fprintf(env.Stdout, "The runner approves no course image: exams bring their own (`image install NAME DIR` installs one for a class).\n")
		return 0
	}
	names := make([]string, 0, len(cfg.Images))
	for name := range cfg.Images {
		names = append(names, name)
	}
	sort.Strings(names)
	width := 0
	for _, name := range names {
		width = max(width, len(name))
	}
	missing := 0
	for _, name := range names {
		reference := cfg.Images[name]
		state, present := imageState(podman, name, reference)
		if !present {
			missing++
		}
		fmt.Fprintf(env.Stdout, "%-*s  %s  %s\n", width, name, reference, state)
	}
	if missing > 0 {
		return 1
	}
	return 0
}

// imageState is what the runner's runtime has of an approved name's image, and whether it has it.
func imageState(podman imagecheck.Podman, name, reference string) (string, bool) {
	var out bytes.Buffer
	err := podman(context.Background(), []string{"image", "inspect", "--format", `{{.Id}} {{index .Labels "` + courseLabel + `"}}`, reference}, &out, &bytes.Buffer{})
	fields := strings.Fields(out.String())
	switch {
	case err != nil || len(fields) == 0:
		return "MISSING: the container runtime does not have it", false
	case len(fields) > 1 && fields[1] == name:
		return "present, installed by image install (" + shortID(fields[0]) + ")", true
	default:
		return "present (" + shortID(fields[0]) + ")", true
	}
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
