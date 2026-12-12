package portalctl

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"exam-platform/internal/imagecheck"
	"exam-platform/internal/imagetest"
	"exam-platform/internal/portalctl/conf"
	"exam-platform/internal/portalctl/sys"
)

// Env is what the command runs in: the machine, the terminal, and where the program is.
type Env struct {
	Sys    sys.System
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Interactive says that a person is at the terminal and can be asked.
	Interactive bool
	// Exe is the path of this program: INSTALL_DIR is where its bin folder is.
	Exe     string
	Version string

	// Podman is how the container runtime is run by the `image` commands: nil is the real one (the person's own for `image check`, the runner account's for
	// the commands that change the server). Tests give a fake.
	Podman imagecheck.Podman
	// Runner is the runner `image test` talks to: nil is the real one (its socket and secret, from its settings). Tests give a fake.
	Runner imagetest.Runner
	// Containers is the runner the `container` commands talk to, and Known reads the exam server's database: nil is the real one (the runner's
	// socket and secret, and the database read as it is, changing nothing). Tests give fakes.
	Containers Containers
	Known      KnownSessions
	// KnownImages is the same for `image prune`.
	KnownImages KnownImages

	// reader is what is read from Stdin, made once: a second reader on the same input would not have what the first has already taken in.
	reader *bufio.Reader
}

// Main runs a command and returns the exit status: 0 done, 1 something stopped it, 2 the command or the configuration is wrong.
func Main(args []string, env Env) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" && (len(args) == 1 || args[1] == "help" || strings.HasPrefix(args[1], "-")) {
		printOverview(env.Stdout)
		return 0
	}
	if args[0] == "help" {
		// help COMMAND is COMMAND --help: the command writes its own help, with its options.
		return Main(append(append([]string{}, args[1:]...), "--help"), env)
	}
	command, rest := args[0], args[1:]
	env.reader = bufio.NewReader(env.Stdin)
	switch command {
	case "version":
		if code, ok := noOperands(newFlags("version", env), rest, env); !ok {
			return code
		}
		fmt.Fprintf(env.Stdout, "cbe-portalctl %s\n", env.Version)
		return 0
	case "sample-config":
		if code, ok := noOperands(newFlags("sample-config", env), rest, env); !ok {
			return code
		}
		fmt.Fprint(env.Stdout, conf.Sample())
		return 0
	case "configure":
		return configure(rest, env)
	case "doctor":
		return doctor(rest, env)
	case "status":
		return status(rest, env)
	case "restart":
		return restart(rest, env)
	case "unconfigure":
		return unconfigure(rest, env)
	case "image":
		return image(rest, env)
	case "container":
		return container(rest, env)
	}
	var top []string // the words that can come first: "image check" is typed as image, then check
	for _, name := range commandNames() {
		if word, _, _ := strings.Cut(name, " "); len(top) == 0 || top[len(top)-1] != word {
			top = append(top, word)
		}
	}
	return unknownCommand(env, command, top, "")
}

func newFlags(name string, env Env) *flag.FlagSet {
	fs := flag.NewFlagSet("cbe-portalctl "+name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	return fs
}

// installDir is where the program is installed: the folder above the bin folder this program is in.
func installDir(env Env) string {
	if dir := path.Dir(env.Exe); path.Base(dir) == "bin" {
		return path.Dir(dir)
	}
	return "/opt/cbe-portal"
}

// load reads the configuration: the file named, or the answers saved by the last run, or nothing (every key at its default).
func load(env Env, file string) (*conf.Values, string, error) {
	install := installDir(env)
	source := file
	if source == "" {
		if saved := path.Join(install, "etc", "cbe-portal.conf"); env.Sys.Stat(saved).Exists {
			source = saved
		}
	}
	v := conf.New()
	if source != "" {
		data, err := env.Sys.ReadFile(source)
		if err != nil {
			return nil, source, err
		}
		if v, err = conf.Parse(strings.NewReader(string(data)), source); err != nil {
			return nil, source, err
		}
	}
	if !v.IsSet("INSTALL_DIR") {
		if err := v.Set("INSTALL_DIR", install); err != nil {
			return nil, source, err
		}
	} else if v.Get("INSTALL_DIR") != install {
		return nil, source, fmt.Errorf("INSTALL_DIR is %s in %s, and this program is installed in %s: the installer puts the files in the same place the configuration says, or INSTALL_DIR is left out", v.Get("INSTALL_DIR"), source, install)
	}
	return v, source, nil
}

func report(env Env, p conf.Problems, source string) bool {
	for _, warning := range p.Warnings {
		fmt.Fprintf(env.Stderr, "warning: %s\n", warning)
	}
	for _, problem := range p.Errors {
		fmt.Fprintf(env.Stderr, "error: %s\n", problem)
	}
	if !p.OK() {
		fmt.Fprintf(env.Stderr, "the configuration%s is not valid\n", of(source))
	}
	return p.OK()
}

func of(source string) string {
	if source == "" {
		return ""
	}
	return " (" + source + ")"
}

func configure(args []string, env Env) int {
	fs := newFlags("configure", env)
	file := fs.String("config", "", "read the configuration from `FILE` (default: the answers the last run saved)")
	yes := fs.Bool("yes", false, "do not ask before changing the machine")
	dry := fs.Bool("dry-run", false, "say what would be done, and change nothing")
	interactive := fs.Bool("interactive", false, "ask the basic questions, starting from the file or the defaults")
	if code, ok := noOperands(fs, args, env); !ok {
		return code
	}
	v, source, err := answers(env, *file, *interactive)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 2
	}
	if !report(env, v.Validate(), source) {
		return 2
	}
	if !*dry && !env.Sys.IsRoot() {
		fmt.Fprintln(env.Stderr, "error: configuring changes the machine: run it as root (sudo), or add --dry-run to see what it would do")
		return 1
	}

	ctx := NewCtx(env.Sys, v, env.Stdout)
	if !machineReady(env, ctx) {
		return 1
	}
	fmt.Fprintln(env.Stdout, "\nWhat is to be done:")
	plan := ConfigurePlan(ctx.L)
	preview, err := Run(ctx, plan, Options{DryRun: true})
	if err != nil || preview.Problems > 0 {
		fmt.Fprintln(env.Stderr, "\nerror: it cannot be done as it is: see the problems above")
		return 1
	}
	if *dry {
		fmt.Fprintf(env.Stdout, "\n%d step(s) to do, %d already done. Nothing was changed.\n", preview.Todo, preview.Done)
		return 0
	}
	if !carryOut(env, ctx, plan, preview, *yes) {
		return 1
	}
	if err := saveConfig(env, ctx, v); err != nil {
		fmt.Fprintf(env.Stderr, "warning: the answers could not be saved in %s: %v\n", ctx.L.SavedConfig(), err)
	} else {
		fmt.Fprintf(env.Stdout, "The answers are saved in %s.\n", ctx.L.SavedConfig())
	}
	fmt.Fprint(env.Stdout, ctx.L.Next())
	return 0
}

// answers are the answers configure works from: the file's, or the last run's, and what a person at a terminal is asked.
func answers(env Env, file string, interactive bool) (*conf.Values, string, error) {
	v, source, err := load(env, file)
	if err != nil {
		return nil, "", err
	}
	asking := interactive || (source == "" && env.Interactive)
	if asking && !env.Interactive {
		return nil, "", errors.New("--interactive needs a terminal")
	}
	if source == "" && !asking {
		return nil, "", errors.New("there is no configuration: pass --config FILE (cbe-portalctl sample-config prints one), or run this at a terminal to be asked")
	}
	if asking {
		if err := ask(env, v); err != nil {
			return nil, "", err
		}
	}
	return v, source, nil
}

// machineReady says what the machine is to be, and what Doctor finds on it; a finding that fails stops the configuration.
func machineReady(env Env, ctx *Ctx) bool {
	l := ctx.L
	fmt.Fprintf(env.Stdout, "cbe-portalctl %s: a server for %s, data in %s\n\nThis machine:\n", env.Version, map[bool]string{true: "question and workspace exams", false: "question exams"}[l.Workspace], l.Data)
	findings := Doctor(ctx)
	for _, f := range findings {
		fmt.Fprintln(env.Stdout, f)
	}
	if Failed(findings) {
		fmt.Fprintln(env.Stderr, "\nerror: this machine cannot be configured yet: put right what failed above, and run this again")
		return false
	}
	return true
}

// carryOut changes the machine as the plan says, once it has a yes (from --yes, or from the person at the terminal).
func carryOut(env Env, ctx *Ctx, plan []Step, preview Result, yes bool) bool {
	if preview.Todo > 0 && !yes {
		if !env.Interactive {
			fmt.Fprintln(env.Stderr, "\nerror: changing the machine needs a yes: add --yes (or run this at a terminal)")
			return false
		}
		if !confirm(env, fmt.Sprintf("\n%d step(s) will change this machine. Go ahead?", preview.Todo)) {
			fmt.Fprintln(env.Stdout, "Nothing was changed.")
			return false
		}
	}
	if preview.Todo == 0 {
		fmt.Fprintln(env.Stdout, "\nNothing to do: this machine is configured as asked.")
		return true
	}
	fmt.Fprintln(env.Stdout, "\nConfiguring:")
	if _, err := Run(ctx, plan, Options{}); err != nil {
		fmt.Fprintf(env.Stderr, "\nerror: %v\nWhat was done stays done: put right the cause and run this again, and it goes on from there.\n", err)
		return false
	}
	return true
}

func saveConfig(env Env, ctx *Ctx, v *conf.Values) error {
	l := ctx.L
	if err := env.Sys.MkdirAll(path.Dir(l.SavedConfig()), 0o755); err != nil {
		return err
	}
	return env.Sys.WriteFile(l.SavedConfig(), []byte(v.Render()), 0o644)
}

func doctor(args []string, env Env) int {
	fs := newFlags("doctor", env)
	file := fs.String("config", "", "check for the configuration in `FILE` (default: the answers the last run saved)")
	if code, ok := noOperands(fs, args, env); !ok {
		return code
	}
	v, source, err := load(env, *file)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 2
	}
	if !report(env, v.Validate(), source) {
		return 2
	}
	findings := Doctor(NewCtx(env.Sys, v, env.Stdout))
	for _, f := range findings {
		fmt.Fprintln(env.Stdout, f)
	}
	if Failed(findings) {
		return 1
	}
	return 0
}

// savedLayout reads the answers the last configure saved.
func savedLayout(env Env) (*Ctx, error) {
	v, source, err := load(env, "")
	if err != nil {
		return nil, err
	}
	if source == "" {
		return nil, errors.New("this machine has not been configured by cbe-portalctl: there are no saved answers (" + path.Join(installDir(env), "etc", "cbe-portal.conf") + ")")
	}
	return NewCtx(env.Sys, v, env.Stdout), nil
}

func status(args []string, env Env) int {
	if code, ok := noOperands(newFlags("status", env), args, env); !ok {
		return code
	}
	ctx, err := savedLayout(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	l := ctx.L
	fmt.Fprintf(env.Stdout, "cbe-portal %s\n  program   %s\n  data      %s\n  server    http://%s\n", env.Version, l.Install, l.Data, l.Bind)
	r := &statusReport{env: env}
	r.services(ctx)
	if l.Workspace {
		r.workspaces(ctx)
	}
	if r.needsRoot {
		fmt.Fprint(env.Stderr, "\n")
		fill(env.Stderr, fmt.Sprintf("The runner's service and the students' containers belong to the account %s, and only root can ask about them: run \"sudo cbe-portalctl status\".", l.RunnerUser), "", "")
	}
	if r.down || r.unread {
		return 1
	}
	return 0
}

// statusReport is what status has said. down: something is not running; unread: something could not be asked about, which is not the
// same and is said differently, but is not a "running" either.
type statusReport struct {
	env                     Env
	down, unread, needsRoot bool
}

func (r *statusReport) unknown(err error) string {
	r.unread = true
	if errors.Is(err, ErrNeedsRoot) {
		r.needsRoot = true
		return "unknown (needs root)"
	}
	return "unknown: " + strings.Join(strings.Fields(err.Error()), " ") // one line: what systemctl or podman said may have several
}

// services says the state of each service.
func (r *statusReport) services(ctx *Ctx) {
	for _, s := range Status(ctx) {
		var state string
		switch {
		case s.Err != nil:
			state = r.unknown(s.Err)
		case s.Active:
			state = "running"
		case s.State == "inactive":
			state, r.down = "stopped", true
		default:
			// failed, activating (a service that is restarted after it failed), deactivating: systemd's own word says more than "stopped".
			state, r.down = s.State, true
		}
		if s.Enabled {
			state += ", at boot"
		}
		fmt.Fprintf(r.env.Stdout, "  %-44s %s\n", s.Unit, state)
	}
}

// workspaces says whether the students' volume is ready, and how many workspaces run.
func (r *statusReport) workspaces(ctx *Ctx) {
	l := ctx.L
	if ok, why := volumeReady(ctx, l.WorkDir); ok {
		fmt.Fprintf(r.env.Stdout, "  %-44s %s: xfs, project quotas\n", "students' volume", l.WorkDir)
	} else {
		fmt.Fprintf(r.env.Stdout, "  %-44s NOT READY: %s\n", "students' volume", why)
		r.down = true
	}
	count := ""
	if n, err := RunningContainers(ctx); err != nil {
		count = r.unknown(err)
	} else {
		count = fmt.Sprint(n)
	}
	fmt.Fprintf(r.env.Stdout, "  %-44s %s\n", "student workspaces running", count)
}

func restart(args []string, env Env) int {
	fs := newFlags("restart", env)
	force := fs.Bool("force", false, "restart even while students are working, or when they cannot be counted")
	if code, ok := noOperands(fs, args, env); !ok {
		return code
	}
	ctx, err := savedLayout(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	if !env.Sys.IsRoot() {
		fmt.Fprintln(env.Stderr, "error: run it as root (sudo)")
		return 1
	}
	if err := Restart(ctx, *force); err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintln(env.Stdout, "The services were restarted.")
	return 0
}

func unconfigure(args []string, env Env) int {
	fs := newFlags("unconfigure", env)
	removeData := fs.Bool("remove-data", false, "also delete the data: the database, the screenshots, the students' folders, the volume and the accounts")
	yes := fs.Bool("yes", false, "do not ask before deleting the data")
	dry := fs.Bool("dry-run", false, "say what would be done, and change nothing")
	if code, ok := noOperands(fs, args, env); !ok {
		return code
	}
	ctx, err := savedLayout(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	if !*dry && !env.Sys.IsRoot() {
		fmt.Fprintln(env.Stderr, "error: run it as root (sudo), or add --dry-run")
		return 1
	}
	if *removeData {
		fmt.Fprintf(env.Stdout, "ALL OF THE DATA OF THIS SERVER IS TO BE DELETED: everything in %s", ctx.L.Data)
		if ctx.L.Workspace && ctx.L.CreateVolume {
			fmt.Fprintf(env.Stdout, ", the volume file %s", ctx.L.VolumeFile)
		}
		fmt.Fprintln(env.Stdout, ", and the accounts. Exams, answers and screenshots are gone for good.")
	} else {
		fmt.Fprintln(env.Stdout, "The services are removed. The data stays: database, screenshots, the students' folders, the volume and the accounts.")
	}
	plan := UnconfigurePlan(ctx.L, *removeData)
	preview, err := Run(ctx, plan, Options{DryRun: true})
	if err != nil || preview.Problems > 0 {
		fmt.Fprintln(env.Stderr, "error: it cannot be done as it is: see the problems above")
		return 1
	}
	if *dry {
		fmt.Fprintf(env.Stdout, "%d step(s) to do. Nothing was changed.\n", preview.Todo)
		return 0
	}
	if *removeData && !*yes {
		if !env.Interactive || !typed(env, "Type  remove-data  to go on: ", "remove-data") {
			fmt.Fprintln(env.Stderr, "Nothing was changed (deleting the data needs --yes, or typing remove-data at a terminal).")
			return 1
		}
	}
	if _, err := Run(ctx, plan, Options{}); err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

// ----- asking

func ask(env Env, v *conf.Values) error {
	in := env.reader
	fmt.Fprintln(env.Stdout, "Answer each question, or press Enter to take what is in the brackets.")
	if !v.IsSet("WORKSPACE_ENABLED") {
		if _, found := env.Sys.LookPath("podman"); found {
			_ = v.Set("WORKSPACE_ENABLED", "yes")
		}
	}
	for _, spec := range conf.Specs {
		if !spec.Basic || !wanted(spec, v) {
			continue
		}
		if spec.Name == "CREATE_XFS_VOLUME" && !v.IsSet(spec.Name) {
			if ok, _ := volumeReady(NewCtx(env.Sys, v, io.Discard), v.Get("WORK_DIR")); !ok {
				_ = v.Set(spec.Name, "yes") // nothing is mounted there: the volume is the thing to make
			}
		}
		for attempt := 0; ; attempt++ {
			fmt.Fprintf(env.Stdout, "\n%s\n%s [%s]: ", spec.Help, spec.Name, shown(v, spec))
			line, err := in.ReadString('\n')
			if err != nil && line == "" {
				return fmt.Errorf("no answer to %s", spec.Name)
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if err := v.Set(spec.Name, line); err != nil {
				fmt.Fprintf(env.Stdout, "  %v\n", err)
				if attempt >= 4 {
					return fmt.Errorf("%s: too many wrong answers", spec.Name)
				}
				continue
			}
			break
		}
	}
	return nil
}

func shown(v *conf.Values, spec conf.Spec) string { return v.Get(spec.Name) }

// wanted says whether a key is asked about now: the workspace keys only for a server with workspaces, and the volume's file and size only
// when the volume is to be made.
func wanted(spec conf.Spec, v *conf.Values) bool {
	if spec.Workspace && !v.Bool("WORKSPACE_ENABLED") {
		return false
	}
	if spec.Name == "XFS_VOLUME_FILE" || spec.Name == "XFS_VOLUME_SIZE" {
		return v.Bool("CREATE_XFS_VOLUME") && v.Get("XFS_DEVICE") == ""
	}
	return true
}

func confirm(env Env, question string) bool {
	fmt.Fprintf(env.Stdout, "%s [y/N] ", question)
	line, _ := env.reader.ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

func typed(env Env, prompt, word string) bool {
	fmt.Fprint(env.Stdout, prompt)
	line, _ := env.reader.ReadString('\n')
	return strings.TrimSpace(line) == word
}

// RealEnv is the environment of the program on a real machine.
func RealEnv(version string) Env {
	exe, _ := os.Executable()
	interactive := false
	if info, err := os.Stdin.Stat(); err == nil {
		interactive = info.Mode()&os.ModeCharDevice != 0
	}
	return Env{Sys: sys.OS{}, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Interactive: interactive, Exe: exe, Version: version}
}
