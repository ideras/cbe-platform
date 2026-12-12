package portalctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"

	"exam-platform/internal/runner"
	"exam-platform/internal/storage"
)

// Containers is what the `container` commands ask of the runner.
type Containers interface {
	List(ctx context.Context) (runner.Listing, error)
	Remove(ctx context.Context, session string) error
}

var _ Containers = (*runner.Client)(nil)

// KnownSessions reads the workspace sessions the exam server's database knows (storage.KnownWorkspaceSessions).
type KnownSessions func(ctx context.Context, database string) (map[string]storage.KnownSession, error)

// What a container is, by what the exam server's database says of its session.
const (
	kindOrphan   = "orphan"   // the database has no such session: its exam was deleted
	kindWorking  = "working"  // the student's session is open
	kindFinished = "finished" // the student is done
	kindRemoved  = "removed"  // the server removed the workspace, and this is what is left
	kindFailed   = "failed"   // the workspace could not be made
)

// containerRow is a container with what the database says of it.
type containerRow struct {
	runner.Container
	Kind  string
	Title string
	// Account and Student say whose container it is, "" when the database has no session of it.
	Account string
	Student string
}

// who names the student of a container in a sentence, or "" when nobody is known.
func (r containerRow) who() string {
	if r.Account == "" {
		return ""
	}
	return strings.TrimSpace(r.Account + " " + r.Student)
}

// leftover is what `container prune` removes: nothing of the exam server's is waiting for it.
func (r containerRow) leftover() bool { return r.Kind == kindOrphan || r.Kind == kindRemoved }

func classify(c runner.Container, known map[string]storage.KnownSession) containerRow {
	k, found := known[c.Session]
	row := containerRow{Container: c, Title: k.ExamTitle, Account: k.Account, Student: k.Student}
	switch {
	case !found:
		row.Kind = kindOrphan
	case k.Taking:
		row.Kind = kindWorking
	case k.State == "removed":
		row.Kind = kindRemoved
	case k.State == "failed":
		row.Kind = kindFailed
	default:
		row.Kind = kindFinished
	}
	return row
}

// container is the `container` command (decision SLOT-3).
func container(args []string, env Env) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, "cbe-portalctl container: name what to do: list, remove or prune\n\n")
		printContainerHelp(env.Stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "-help":
		printContainerHelp(env.Stdout)
		return 0
	case "list":
		return containerList(args[1:], env)
	case "remove":
		return containerRemove(args[1:], env)
	case "prune":
		return containerPrune(args[1:], env)
	}
	return unknownCommand(env, "container "+args[0], []string{"container list", "container remove", "container prune"}, "container")
}

// containerView is what the commands work from: the runner, and the containers it has, each with what the database says of it.
type containerView struct {
	runner   Containers
	listing  runner.Listing
	rows     []containerRow
	database string
}

// openContainers asks the runner for its containers, and then the database for its sessions. The runner is asked first: a container
// made between the two is then known to the database, where the other way round it would look like a leftover.
func openContainers(ctx context.Context, env Env) (*containerView, error) {
	c, err := serverForImages(env)
	if err != nil {
		return nil, err
	}
	_, cfg, err := readRunnerSettings(env, c.L)
	if err != nil {
		return nil, err
	}
	view := &containerView{runner: env.Containers, database: c.L.Database}
	if view.runner == nil {
		client, err := realRunner(env, cfg)
		if err != nil {
			return nil, err
		}
		view.runner = client
	}
	if view.listing, err = view.runner.List(ctx); err != nil {
		return nil, listFailure(err)
	}
	read := env.Known
	if read == nil {
		read = storage.KnownWorkspaceSessions
	}
	known, err := read(ctx, c.L.Database)
	if err != nil {
		return nil, fmt.Errorf("reading the exam server's database (%s): %w", c.L.Database, err)
	}
	// A database that knows none of the containers is more likely the wrong one than a server whose exams were all deleted.
	if len(known) == 0 && len(view.listing.Containers) > 0 {
		view.rows = classifyAll(view.listing.Containers, known)
		return view, errNoSessionsKnown
	}
	view.rows = classifyAll(view.listing.Containers, known)
	return view, nil
}

// listFailure says what is wrong when the runner could not list its containers. A runner that answers 405 is one that is running a
// release older than the program that was installed over it: the upgrade does not restart it.
func listFailure(err error) error {
	var failure *runner.APIError
	if errors.As(err, &failure) && failure.Status == http.StatusMethodNotAllowed {
		return errors.New("the runner does not know this question: it is running an older release than the one installed. Run \"sudo cbe-portalctl restart\" so that it runs what is installed")
	}
	return fmt.Errorf("asking the runner for its containers (is it running? \"cbe-portalctl status\" says): %w", err)
}

// errNoSessionsKnown says the database knows no workspace session at all.
var errNoSessionsKnown = errors.New("the database has no workspace sessions, so every container would look like a leftover")

func classifyAll(containers []runner.Container, known map[string]storage.KnownSession) []containerRow {
	rows := make([]containerRow, 0, len(containers))
	for _, c := range containers {
		rows = append(rows, classify(c, known))
	}
	return rows
}

func containerList(args []string, env Env) int {
	if code, ok := noOperands(newFlags("container list", env), args, env); !ok {
		return code
	}
	view, err := openContainers(context.Background(), env)
	if err != nil && !errors.Is(err, errNoSessionsKnown) {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	writeRows(env, view.rows)
	left := 0
	for _, row := range view.rows {
		if row.leftover() {
			left++
		}
	}
	fmt.Fprintf(env.Stdout, "\n%d containers; %s; %d left over (no session of the exam server's wants them: \"container prune\" removes them).\n", len(view.rows), budgetWords(view.listing), left)
	if err != nil {
		fmt.Fprintf(env.Stderr, "warning: %v: is %s the server's database?\n", err, view.database)
	}
	return 0
}

func budgetWords(l runner.Listing) string {
	if l.BudgetMB == 0 {
		return fmt.Sprintf("%d MB of memory counted, no budget", l.CommittedMB)
	}
	return fmt.Sprintf("%d of %d MB of the memory budget counted", l.CommittedMB, l.BudgetMB)
}

func writeRows(env Env, rows []containerRow) {
	w := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SESSION\tACCOUNT\tSTUDENT\tEXAM\tSTATE\tMEMORY\tCOUNTED\tKIND")
	for _, row := range rows {
		exam := row.Title
		if exam == "" {
			exam = row.Exam
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d MB\t%s\t%s\n", row.Session, orDash(row.Account), orDash(shorten(row.Student, 28)), shorten(exam, 28), row.State, row.MemoryMB, yesNo(row.Counted), row.Kind)
	}
	w.Flush()
}

// orDash keeps a column of the table that has nothing to say from looking like a gap.
func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func shorten(text string, width int) string {
	if r := []rune(text); len(r) > width {
		return string(r[:width-1]) + "…"
	}
	return text
}

// removeRows removes the containers of rows through the runner, which removes the container, its /work folder and quota, its socket
// folder and its note. It returns how many it could not remove.
func removeRows(ctx context.Context, env Env, view *containerView, rows []containerRow) int {
	failed := 0
	for _, row := range rows {
		if err := view.runner.Remove(ctx, row.Session); err != nil {
			fmt.Fprintf(env.Stderr, "error: %s: %v\n", row.Session, err)
			failed++
			continue
		}
		fmt.Fprintf(env.Stdout, "removed %s\n", row.Session)
	}
	return failed
}

// proceed asks whether to go on with removing rows, unless --yes said so: a program with no terminal to ask at does not guess.
func proceed(env Env, rows []containerRow, yes bool) bool {
	writeRows(env, rows)
	if yes {
		return true
	}
	if !env.Interactive {
		fmt.Fprintln(env.Stderr, "error: there is no one to ask: add --yes to remove them")
		return false
	}
	return confirm(env, fmt.Sprintf("\nRemove %d container(s) with their /work folders? Their files cannot be brought back.", len(rows)))
}

func containerPrune(args []string, env Env) int {
	fs := newFlags("container prune", env)
	yes := fs.Bool("yes", false, "do not ask before removing")
	force := fs.Bool("force", false, "go on although the database knows none of the containers (it may be the wrong one)")
	if code, ok := noOperands(fs, args, env); !ok {
		return code
	}
	ctx := context.Background()
	view, err := openContainers(ctx, env)
	if errors.Is(err, errNoSessionsKnown) && *force {
		err = nil
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v (%s)\n", err, view.databaseHint(err))
		return 1
	}
	var rows []containerRow
	for _, row := range view.rows {
		if row.leftover() {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		fmt.Fprintln(env.Stdout, "Nothing to remove: every container is wanted by a session of the exam server.")
		return 0
	}
	if !proceed(env, rows, *yes) {
		return 1
	}
	if removeRows(ctx, env, view, rows) > 0 {
		return 1
	}
	return 0
}

// databaseHint says what to look at when the database knows no sessions.
func (v *containerView) databaseHint(err error) string {
	if v != nil && errors.Is(err, errNoSessionsKnown) {
		return "if " + v.database + " is the server's database, add --force"
	}
	return "nothing was removed"
}

func containerRemove(args []string, env Env) int {
	fs := newFlags("container remove", env)
	yes := fs.Bool("yes", false, "do not ask before removing")
	force := fs.Bool("force", false, "remove a container whose student is still working, or when the database knows none of the containers")
	sessions, code, ok := parseArgs(fs, args, env)
	if !ok {
		return code
	}
	if len(sessions) == 0 {
		return usageError(env, "container remove", "it takes one or more SESSION")
	}
	ctx := context.Background()
	view, err := openContainers(ctx, env)
	if errors.Is(err, errNoSessionsKnown) && *force {
		err = nil
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v (%s)\n", err, view.databaseHint(err))
		return 1
	}
	rows, problems := pick(view.rows, sessions, *force)
	if len(problems) > 0 {
		fmt.Fprintf(env.Stderr, "error: %s\nnothing was removed\n", strings.Join(problems, "\n       "))
		return 1
	}
	if !proceed(env, rows, *yes) {
		return 1
	}
	if removeRows(ctx, env, view, rows) > 0 {
		return 1
	}
	return 0
}

// pick finds the sessions asked for among the rows, and says what is wrong with the ones that cannot be removed.
func pick(rows []containerRow, sessions []string, force bool) ([]containerRow, []string) {
	byID := map[string]containerRow{}
	for _, row := range rows {
		byID[row.Session] = row
	}
	var picked []containerRow
	var problems []string
	for _, session := range sessions {
		row, found := byID[session]
		switch {
		case !found:
			problems = append(problems, session+" is not a container (or a note) of the runner: \"container list\" shows them")
		case row.Kind == kindWorking && !force:
			problems = append(problems, session+" is a student ("+row.who()+") who is working in "+shorten(row.Title, 40)+": its files would be lost (--force removes it anyway)")
		default:
			picked = append(picked, row)
		}
	}
	return picked, problems
}
