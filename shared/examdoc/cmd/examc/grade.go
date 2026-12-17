package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"exam-platform/shared/examdoc"
	"exam-platform/shared/gradeoutput"
)

const (
	defaultGradeTimeout = 5 * time.Minute // the server's, for an exam with no grade_timeout
	maxGradeOutput      = 256 << 10       // what the server keeps of a run's standard output
	maxNamed            = 10              // files named in a list
)

// runGrade tries the grade program of the package at path on the work of a student who changed the files of the folder submission, and prints what
// the server would read of it: the points, the log and the details of each TODO, and what is wrong with them. The run is like the server's in what
// reaches grade (the files the exam submits, its working folder, HOME and CBE_GRADING) but it is not in a container: grade, and the code it runs,
// are this user's programs.
// It returns 0 when the server would take the run and would leave nothing of it out.
func runGrade(path, submission string) int {
	if runtime.GOOS == "windows" {
		fmt.Fprintln(os.Stderr, "-grade needs Linux or macOS (on Windows, run it inside WSL)")
		return 2
	}
	dir, ok := workspacePackage(path)
	if !ok {
		fmt.Fprintln(os.Stderr, "-grade is for workspace packages: give examc the package folder")
		return 2
	}
	exam, bundles, err := examdoc.CompileWorkspaceDir(dir)
	var problems examdoc.Problems
	if errors.As(err, &problems) {
		return cannotBeImported(path, problems)
	}
	if bundles.Grading == nil {
		fmt.Fprintln(os.Stderr, "the package has no grading folder")
		return 1
	}
	timeout := defaultGradeTimeout
	if seconds := exam.Workspace.GradeTimeoutSeconds; seconds != nil {
		timeout = time.Duration(*seconds) * time.Second
	}
	if err := tryGrade(exam, bundles, submission, timeout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// tryGrade makes the folders of a run, runs grade in them and prints its results. The error says why the run fails, or what of it is left out.
func tryGrade(exam examdoc.WorkspaceExam, bundles examdoc.WorkspaceBundles, submission string, timeout time.Duration) error {
	if info, err := os.Stat(submission); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf("%s is not a folder: -grade takes the folder that holds the files a student would have changed", submission)
	}
	folder, err := os.MkdirTemp("", "examc-grade-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)
	if folder, err = filepath.EvalSymlinks(folder); err != nil { // on macOS the temporary folders are under a link: grade sees the real path
		return err
	}
	hidden, project, work := filepath.Join(folder, "grading"), filepath.Join(folder, "project"), filepath.Join(folder, "work")
	if err := errors.Join(unpack(bundles.Grading.Data, hidden), unpack(bundles.Starter.Data, project)); err != nil {
		return err
	}
	if _, _, err := copyFiles(submission, project, func(string) bool { return true }); err != nil {
		return err
	}
	submitted, left, err := copyFiles(project, work, func(name string) bool { return isSubmitted(name, exam.Workspace) })
	if err != nil {
		return err
	}
	fmt.Printf("the starter with the files of %s: submitted %d%s\n", submission, submitted, leftOut(left))

	start := time.Now()
	printed, err := execGrade(folder, work, timeout)
	if err != nil {
		return err
	}
	took := time.Since(start)
	todos := make([]gradeoutput.Todo, 0, len(exam.Content.Todos))
	for _, todo := range exam.Content.Todos {
		todos = append(todos, gradeoutput.Todo{ID: todo.ID, Points: todo.Points})
	}
	results, total, worth, err := gradeoutput.Parse(printed, todos)
	if err != nil {
		return fmt.Errorf("the run fails (malformed): %w", err)
	}
	for _, result := range results {
		printResult(result, todos)
		if slices.ContainsFunc(result.Details, func(detail gradeoutput.Detail) bool { return strings.Contains(detail.Text, hidden) }) {
			fmt.Printf("note: the details of %s name a file of grading/; look that they show nothing of the hidden tests\n", result.TodoID)
		}
	}
	fmt.Printf("total: %g%s points in %.1f s\n", total, outOf(worth), took.Seconds())
	return resultProblems(results, todos)
}

// execGrade runs grade as the server does, and returns its standard output. What it writes to standard error is shown as it comes.
func execGrade(folder, work string, timeout time.Duration) (string, error) {
	interrupted, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(interrupted, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, filepath.Join(folder, "grading", "grade"))
	command.Dir = work
	command.Env = append(os.Environ(), "HOME="+work, "WORK="+work, "PWD="+work, "CBE_GRADING=1")
	var out bytes.Buffer
	command.Stdout, command.Stderr = &out, os.Stderr
	command.WaitDelay = 2 * time.Second // a program that grade left running may hold its output open
	defer ownSession(command)()
	err := command.Run()
	var exit *exec.ExitError
	switch {
	case interrupted.Err() != nil:
		return "", errors.New("interrupted")
	case ctx.Err() != nil:
		return "", fmt.Errorf("the run fails (timeout): grade did not finish within %s", timeout)
	case errors.As(err, &exit):
		return "", fmt.Errorf("the run fails (crash): grade ended with %s; it must end with exit code 0 after printing its JSON", exit)
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return "", fmt.Errorf("grade cannot be run: %w", err)
	case out.Len() > maxGradeOutput:
		return "", fmt.Errorf("the run fails (malformed): grade printed %d bytes, and the server keeps %d", out.Len(), maxGradeOutput)
	}
	return out.String(), nil
}

// isSubmitted says whether the exam submits the file, as the server does: no ignore pattern matches it, and a submit pattern does, if there are any.
func isSubmitted(name string, settings examdoc.WorkspaceSettings) bool {
	matches := func(pattern string) bool { return examdoc.GlobMatch(pattern, filepath.ToSlash(name)) }
	return !slices.ContainsFunc(settings.Ignore, matches) && (len(settings.Submit) == 0 || slices.ContainsFunc(settings.Submit, matches))
}

// copyFiles copies the files of one folder that keep takes to another, over the ones that are there. It returns how many, and the names of the rest.
func copyFiles(from, to string, keep func(name string) bool) (copied int, left []string, err error) {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return 0, nil, err
	}
	err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if !keep(name) {
			left = append(left, name)
			return nil
		}
		copied++
		return copyEntry(path, filepath.Join(to, name), entry)
	})
	return copied, left, err
}

// copyEntry copies a file, with its permissions, or a symbolic link as it is.
func copyEntry(from, to string, entry fs.DirEntry) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if entry.Type()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return os.Symlink(target, to)
	}
	if !entry.Type().IsRegular() {
		return fmt.Errorf("%s is not a file, a folder or a link", from)
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, info.Mode().Perm())
}

// unpack writes a bundle of the compiler to a new folder: the compiler has checked its names and its links.
func unpack(bundle []byte, folder string) error {
	archive := tar.NewReader(bytes.NewReader(bundle))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(folder, filepath.FromSlash(header.Name))
		switch header.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, 0o755)
		case tar.TypeSymlink:
			err = os.Symlink(header.Linkname, target)
		default:
			var data []byte
			if data, err = io.ReadAll(archive); err == nil {
				err = os.WriteFile(target, data, header.FileInfo().Mode().Perm())
			}
		}
		if err != nil {
			return err
		}
	}
}

// printResult prints what grade said of a TODO: the points, the log, and the blocks that the student reads.
func printResult(result gradeoutput.Result, todos []gradeoutput.Todo) {
	said := "not passed"
	if result.Passed {
		said = "passed"
	}
	var worth *float64
	for _, todo := range todos {
		if todo.ID == result.TodoID {
			worth = todo.Points
		}
	}
	fmt.Printf("%s: %s, %g%s points\n", result.TodoID, said, result.Points, outOf(worth))
	printBlock("log", result.Log)
	for _, detail := range result.Details {
		printBlock(strings.TrimSpace(detail.Kind+" "+detail.Lang+detail.Tone), detail.Text)
	}
}

// printBlock prints a text beside its label, every line of it under the first.
func printBlock(label, text string) {
	if text = strings.TrimRight(text, "\n"); text != "" {
		fmt.Printf("  %-12s %s\n", label, strings.ReplaceAll(text, "\n", "\n"+strings.Repeat(" ", 15)))
	}
}

// resultProblems says what the server would leave out or not find in the results, or nil.
func resultProblems(results []gradeoutput.Result, todos []gradeoutput.Todo) error {
	var problems []error
	given := map[string]bool{}
	for _, result := range results {
		given[result.TodoID] = true
		if !result.Known {
			problems = append(problems, fmt.Errorf("%s: the exam has no TODO item with this ID, so its points do not count", result.TodoID))
		}
		switch {
		case result.DetailsProblem != "":
			problems = append(problems, fmt.Errorf("%s: its details are left out: %s", result.TodoID, result.DetailsProblem))
		case result.Details == nil:
			fmt.Printf("note: %s has no details, so the student's report is made from its log\n", result.TodoID)
		}
	}
	for _, todo := range todos {
		if !given[todo.ID] {
			problems = append(problems, fmt.Errorf("%s: grade gave it no result", todo.ID))
		}
	}
	return errors.Join(problems...)
}

// outOf is " of N", or nothing when there is no N.
func outOf(worth *float64) string {
	if worth == nil {
		return ""
	}
	return fmt.Sprintf(" of %g", *worth)
}

// leftOut names the files that the exam does not submit: grade does not see them.
func leftOut(names []string) string {
	if len(names) == 0 {
		return ""
	}
	more := ""
	if len(names) > maxNamed {
		names, more = names[:maxNamed], fmt.Sprintf(" and %d more", len(names)-maxNamed)
	}
	return fmt.Sprintf("; left out by submit or ignore: %s%s", strings.Join(names, ", "), more)
}
