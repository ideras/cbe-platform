// Command examc checks an exam written in Markdown and prints the exam document the server takes.
//
//	examc exam.md                    check the file and print a summary
//	examc -json exam.md              print the compiled exam document (without a PIN)
//	examc -fill answers.json exam.md print the exam filled in with the answers, as a student's file looks
//
//	examc lab/                       check a workspace package: a folder that holds workspace.md (or the path of workspace.md)
//	examc -json lab/                 print the compiled workspace document (it holds the hashes of the bundles, not the bundles)
//	examc -bundles out/ lab/         also write the bundles (starter.tar, grading.tar, image.tar) to out/
//	examc -grade files/ lab/         run the package's grade on the starter with the files of a folder on top, and print the results
//
// -grade runs grade, and the code in the folder, on this computer and not in a container. It is for a teacher's own solution and mistakes,
// never for the files of a student.
//
// The pictures of an exam (![alt](figure.svg)) are read from the folder of the exam file, so examc finds them from any working
// directory. -json prints them embedded in the exam's HTML, as the proctor application imports them.
//
// The PIN is never read from the command line, where other users of the computer could see it; the proctor application
// asks for it when importing the exam.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"exam-platform/shared/calc"
	"exam-platform/shared/examdoc"
)

func main() {
	asJSON := flag.Bool("json", false, "print the compiled exam document instead of a summary")
	fill := flag.String("fill", "", "print the exam with the answers of this JSON file (slot ID to answer) filled in")
	bundles := flag.String("bundles", "", "for a workspace package: write its starter, grading and image bundles (tar files) to this folder")
	grade := flag.String("grade", "", "for a workspace package: run its grade on the starter with the files of this folder on top, as a student would submit them, and print the results.\nIt runs them on this computer, not in a container: use it with your own files, never with a student's")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: examc [-json | -fill answers.json] exam.md")
		fmt.Fprintln(flag.CommandLine.Output(), "       examc [-json] [-bundles folder] package-folder")
		fmt.Fprintln(flag.CommandLine.Output(), "       examc -grade folder package-folder")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 || *asJSON && *fill != "" || *grade != "" && (*asJSON || *fill != "" || *bundles != "") {
		flag.Usage()
		os.Exit(2)
	}
	if *grade != "" {
		os.Exit(runGrade(flag.Arg(0), *grade))
	}
	os.Exit(runWith(flag.Arg(0), *asJSON, *fill, *bundles))
}

// workspacePackage says whether path names a workspace package, and where its folder is: a folder is a package, and so is a file
// called workspace.md. Anything else is a question exam.
func workspacePackage(path string) (string, bool) {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return "", false
	case info.IsDir():
		return path, true
	case filepath.Base(path) == "workspace.md":
		return filepath.Dir(path), true
	}
	return "", false
}

func run(path string, asJSON bool, fillPath string) int { return runWith(path, asJSON, fillPath, "") }

func runWith(path string, asJSON bool, fillPath, bundlesPath string) int {
	if dir, ok := workspacePackage(path); ok {
		if fillPath != "" {
			fmt.Fprintln(os.Stderr, "-fill is for question exams; a workspace package has no answer fields to fill in")
			return 2
		}
		return runWorkspace(path, dir, asJSON, bundlesPath)
	}
	if bundlesPath != "" {
		fmt.Fprintln(os.Stderr, "-bundles is for workspace packages: give examc the package folder")
		return 2
	}
	source, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if fillPath != "" {
		return runFill(source, path, fillPath)
	}
	exam, err := examdoc.CompileDir(source, filepath.Dir(path))
	var problems examdoc.Problems
	if errors.As(err, &problems) {
		return cannotBeImported(path, problems)
	}
	if asJSON {
		return printJSON(exam)
	}
	summarize(exam)
	return 0
}

// cannotBeImported says the problems that keep an exam or a package from being imported, and returns the exit code that says so.
func cannotBeImported(path string, problems examdoc.Problems) int {
	fmt.Fprintf(os.Stderr, "%s cannot be imported:\n", path)
	for _, problem := range problems {
		fmt.Fprintln(os.Stderr, "  "+problem)
	}
	return 1
}

// printJSON prints a compiled document as the server takes it, and returns the exit code.
func printJSON(document any) int {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(document); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// summarize prints the summary of a question exam: its settings, its exercises and items with their answer fields, and the total.
func summarize(exam examdoc.Exam) {
	fmt.Printf("%s\n", exam.Title)
	fmt.Printf("  %d min, navigation %s, %d answer fields\n", exam.DurationSeconds/60, exam.Navigation, exam.Content.SlotCount())
	if summary := calculatorSummary(exam.Tools); summary != "" {
		fmt.Printf("  %s\n", summary)
	}
	for _, exercise := range exam.Content.Exercises {
		fmt.Printf("  %-4s %s%s\n", exercise.ID, exercise.Title, points(exercise.Points))
		for _, slot := range exercise.Slots {
			fmt.Printf("         %s (%s)\n", slot.ID, slot.Kind)
		}
		for _, item := range exercise.Items {
			fmt.Printf("    %-4s %s%s\n", item.ID, item.Title, points(item.Points))
			for _, slot := range item.Slots {
				fmt.Printf("           %s (%s)\n", slot.ID, slot.Kind)
			}
		}
	}
	if total, ok := exam.Content.Points(); ok {
		fmt.Printf("  total: %g points\n", total)
	}
}

// runFill prints the exam with a student's answers in it, to see the format by hand. The original front matter is kept;
// the dashboard replaces it with the submission's.
func runFill(source []byte, examPath, answersPath string) int {
	data, err := os.ReadFile(answersPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var answers map[string]string
	if err := json.Unmarshal(data, &answers); err != nil {
		fmt.Fprintf(os.Stderr, "%s: not a JSON object of slot ID to answer: %v\n", answersPath, err)
		return 1
	}
	if answers == nil {
		answers = map[string]string{}
	}
	filled, err := examdoc.Fill(source, answers, frontMatter(source))
	var problems examdoc.Problems
	if errors.As(err, &problems) {
		fmt.Fprintf(os.Stderr, "%s cannot be filled in:\n", examPath)
		for _, problem := range problems {
			fmt.Fprintln(os.Stderr, "  "+problem)
		}
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := os.Stdout.Write(filled); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// frontMatter returns the leading --- block of the file, delimiters included, as a string without a trailing newline.
func frontMatter(source []byte) string {
	source = bytes.TrimPrefix(source, []byte("\xef\xbb\xbf"))
	lines := strings.Split(strings.ReplaceAll(string(source), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(lines[:i+1], "\n")
		}
	}
	return ""
}

// calculatorSummary describes the exam's calculator for the summary, or "" when there is none. It shows the
// effective configuration, the way GET /exam sends it to the student application. The angle setting is named only
// when the exam enables scientific mode: it affects the trigonometric functions alone, which no other mode has.
func calculatorSummary(tools *calc.Tools) string {
	if tools == nil || !tools.On() {
		return ""
	}
	effective := tools.Effective()
	c := effective.Calculator
	parts := []string{"calculator: " + strings.Join(c.Modes, ", ")}
	if calc.ModeEnabled(effective, calc.ModeScientific) {
		switch c.AngleMode {
		case calc.AngleDegrees:
			parts = append(parts, "degrees")
		case calc.AngleRadians:
			parts = append(parts, "radians")
		default:
			parts = append(parts, "selectable angle")
		}
	}
	if n := len(c.DisabledFunctions); n > 0 {
		plural := ""
		if n > 1 {
			plural = "s"
		}
		parts = append(parts, fmt.Sprintf("%d function%s disabled", n, plural))
	}
	return strings.Join(parts, " · ")
}

func points(value *float64) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf(" [%g pts]", *value)
}

// runWorkspace checks the workspace package in dir and prints the summary or, with asJSON, the compiled document.
func runWorkspace(path, dir string, asJSON bool, bundlesPath string) int {
	exam, bundles, err := examdoc.CompileWorkspaceDir(dir)
	var problems examdoc.Problems
	if errors.As(err, &problems) {
		return cannotBeImported(path, problems)
	}
	if bundlesPath != "" {
		if err := writeBundles(bundlesPath, bundles); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if asJSON {
		return printJSON(exam)
	}
	summarizeWorkspace(exam)
	summarizeBundles(exam.Workspace, bundles)
	return 0
}

// summarizeWorkspace prints the summary of a workspace exam: its settings, its buttons, its resources, its TODO list and the total.
func summarizeWorkspace(exam examdoc.WorkspaceExam) {
	workspace := exam.Workspace
	terminal := "off"
	if workspace.Terminal {
		terminal = "on"
	}
	fmt.Printf("%s\n", exam.Title)
	image := "image " + workspace.Image
	if workspace.Image == "" {
		image = "a base image of its own (image/Containerfile)"
	}
	fmt.Printf("  workspace exam, %d min, %s, terminal %s\n", exam.DurationSeconds/60, image, terminal)
	if summary := calculatorSummary(exam.Tools); summary != "" {
		fmt.Printf("  %s\n", summary)
	}
	var buttons []string
	if workspace.Run != "" {
		buttons = append(buttons, "run: "+workspace.Run)
	}
	if workspace.Check != "" {
		buttons = append(buttons, "check: "+workspace.Check)
	}
	if len(buttons) > 0 {
		fmt.Printf("  %s\n", strings.Join(buttons, " · "))
	}
	fmt.Printf("  resources: %g cpu, %d MiB memory, %d MiB disk\n", workspace.Resources.CPU, workspace.Resources.MemoryMB, workspace.Resources.DiskMB)
	for _, todo := range exam.Content.Todos {
		fmt.Printf("  %-4s %s%s\n", todo.ID, plainHTML(todo.TextHTML), points(todo.Points))
	}
	if total, ok := exam.Content.Points(); ok {
		fmt.Printf("  total: %g points\n", total)
	}
}

// summarizeBundles prints what the package's bundles hold, and the warnings of its image's Containerfile.
func summarizeBundles(workspace examdoc.WorkspaceSettings, bundles examdoc.WorkspaceBundles) {
	fmt.Printf("  starter bundle: %s\n", describeBundle(bundles.Starter))
	if bundles.Grading != nil {
		fmt.Printf("  grading bundle: %s\n", describeBundle(*bundles.Grading))
	} else {
		fmt.Println("  no grading folder")
	}
	if bundles.Image != nil {
		from := workspace.Image
		if from == "" {
			from = "the base its Containerfile names"
		}
		fmt.Printf("  image bundle: %s (the exam's own image, built from %s before it is published)\n", describeBundle(*bundles.Image), from)
		for _, warning := range bundles.ImageWarnings {
			fmt.Printf("  warning: %s\n", warning)
		}
	}
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

// plainHTML is the text of an HTML fragment, for the summary.
func plainHTML(fragment string) string {
	return html.UnescapeString(tagPattern.ReplaceAllString(fragment, ""))
}

func describeBundle(bundle examdoc.Bundle) string {
	return fmt.Sprintf("%d files, %d bytes, %s", bundle.Files, bundle.Size, bundle.Hash)
}

// writeBundles writes the starter bundle and, when the package has one, the grading bundle to the folder.
func writeBundles(folder string, bundles examdoc.WorkspaceBundles) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(folder, "starter.tar"), bundles.Starter.Data, 0o644); err != nil {
		return err
	}
	if bundles.Grading != nil {
		if err := os.WriteFile(filepath.Join(folder, "grading.tar"), bundles.Grading.Data, 0o644); err != nil {
			return err
		}
	}
	if bundles.Image != nil {
		return os.WriteFile(filepath.Join(folder, "image.tar"), bundles.Image.Data, 0o644)
	}
	return nil
}
