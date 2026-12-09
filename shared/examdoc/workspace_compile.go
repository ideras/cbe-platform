package examdoc

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"exam-platform/shared/containerfile"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const (
	maxWorkspaceSource = 4 << 20
	maxTodos           = 100
	maxCommandBytes    = 1000
	maxImageNameBytes  = 128
)

var (
	// imagePattern is a course image name such as cbe/cpp20: lowercase words joined by / and . _ -, with no tag or digest.
	imagePattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
	// todoPattern is a TODO item at the start of a line: a GFM task-list item, or the bare [ ] the plan's example uses.
	todoPattern = regexp.MustCompile(`^(?:[-*+][ \t]+)?\[[ xX]\](?:[ \t]+(.*))?$`)
	// misplacedTodoPattern finds a TODO item that is not at the start of its line: indented, in a quote or numbered.
	misplacedTodoPattern = regexp.MustCompile(`^[ \t>]*(?:(?:[-*+]|[0-9]{1,9}[.)])[ \t]+)?\[[ xX]\](?:[ \t]|$)`)
	// attributesPattern finds the {#id points=N} at the end of a TODO item.
	attributesPattern = regexp.MustCompile(`[ \t]*(\{[^{}]*\})[ \t]*$`)
	fenceOpenPattern  = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	cpuPattern        = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,2})?$`)
	sizePattern       = regexp.MustCompile(`^([0-9]{1,6})([mMgG])$`)
	// picturePattern is the name of a file that is a picture: one beside workspace.md that the instructions do not show is told how to.
	picturePattern = regexp.MustCompile(`(?i)\.(?:png|jpe?g|gif|svg|webp|bmp)$`)
)

// workspaceFiles are the entries a package folder may hold.
var workspaceFiles = map[string]bool{"workspace.md": true, "project": true, "grading": true, "image": true}

// CompileWorkspaceDir compiles the workspace package in dir: the folder that holds workspace.md. Nothing in the package can
// reach outside dir, not even through a symbolic link. It returns Problems when the package cannot be compiled.
func CompileWorkspaceDir(dir string) (WorkspaceExam, WorkspaceBundles, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return WorkspaceExam{}, WorkspaceBundles{}, Problems{"the package folder cannot be opened: " + err.Error()}
	}
	defer root.Close()
	return CompileWorkspaceFS(root.FS())
}

// CompileWorkspaceFS compiles a workspace package whose root is pkg (section 5 of the workspace plan):
//
//	workspace.md   settings, instructions and the TODO list (required)
//	project/       the starter files, copied to /work (required, may be empty)
//	grading/       hidden tests, never sent to students (optional; it must hold an executable file called grade)
//
// The document it returns holds the hashes of the two bundles and nothing of the grading folder. The bundles hold the bytes.
// Everything wrong with the package comes back together as Problems, each naming its line or its path.
func CompileWorkspaceFS(pkg fs.FS) (WorkspaceExam, WorkspaceBundles, error) {
	entries, err := fs.ReadDir(pkg, ".")
	if err != nil {
		return WorkspaceExam{}, WorkspaceBundles{}, Problems{"the package folder cannot be read: " + err.Error()}
	}
	w := &workspaceCompile{pkg: pkg, kinds: map[string]fs.FileMode{}}
	strangers := w.readEntries(entries)
	pictureRoots := w.markdown()
	w.checkStrangers(strangers, pictureRoots)
	w.project()
	w.grading()
	w.image()
	// An exam has an image: a course image the server has (image:), or a base of its own (image/Containerfile and no image:).
	if _, hasFolder := w.kinds["image"]; !hasFolder && !w.exam.Workspace.imageGiven && len(w.problems) == 0 {
		w.add("the exam needs an image: name a course image of the server in the front matter (image: cbe/cpp20), or give the package an image/ folder whose Containerfile starts FROM any base image (image: is then left out)")
	}
	if len(w.problems) > 0 {
		return WorkspaceExam{}, WorkspaceBundles{}, w.problems
	}
	w.exam.Kind = KindWorkspace
	return w.exam, w.bundles, nil
}

// workspaceCompile is one compile of a workspace package: the kind of each entry at its root, what has been compiled so far,
// and the problems found.
type workspaceCompile struct {
	pkg      fs.FS
	kinds    map[string]fs.FileMode
	exam     WorkspaceExam
	bundles  WorkspaceBundles
	problems Problems
}

// add records a problem, up to maxProblems and a last one saying there are more.
func (w *workspaceCompile) add(format string, args ...any) {
	if len(w.problems) == maxProblems {
		w.problems = append(w.problems, "more problems were found; fix these first")
	}
	if len(w.problems) < maxProblems {
		w.problems = append(w.problems, fmt.Sprintf(format, args...))
	}
}

// report records a problem of workspace.md with its line.
func (w *workspaceCompile) report(line int, format string, args ...any) {
	w.add("line %d: "+format, append([]any{line}, args...)...)
}

// readEntries notes the kind of each entry at the package root, and returns the names that are not part of a package.
func (w *workspaceCompile) readEntries(entries []fs.DirEntry) []string {
	var strangers []string
	for _, entry := range entries {
		name := entry.Name()
		w.kinds[name] = entry.Type()
		if !workspaceFiles[name] && !strings.HasPrefix(name, ".") && name != "Thumbs.db" && name != "desktop.ini" {
			strangers = append(strangers, name)
		}
	}
	return strangers
}

// markdown compiles workspace.md, and returns the first name of every picture path its instructions use.
func (w *workspaceCompile) markdown() map[string]bool {
	switch mode, found := w.kinds["workspace.md"]; {
	case !found:
		w.add("workspace.md is missing: it holds the settings, the instructions and the TODO list")
	case !mode.IsRegular():
		w.add("workspace.md must be a regular file")
	default:
		source, err := readSource(w.pkg, "workspace.md")
		if err != nil {
			w.add("workspace.md: %v", err)
			break
		}
		return compileWorkspaceMarkdown(source, w.pkg, &w.exam, w.report, w.add)
	}
	return map[string]bool{}
}

// checkStrangers reports what else the package holds. Anything else in the package must be a picture the instructions use, next
// to workspace.md or in a folder under the package. A picture they do not show is told how to show it: its name, like any other,
// needs nothing more.
func (w *workspaceCompile) checkStrangers(strangers []string, pictureRoots map[string]bool) {
	for _, name := range strangers {
		switch {
		case pictureRoots[name]:
		case w.kinds[name].IsRegular() && picturePattern.MatchString(name):
			written := name
			if strings.ContainsAny(name, " \t") {
				written = "<" + name + ">"
			}
			w.add("%s: the instructions do not show this picture; show it with ![what it shows](%s) in workspace.md, put it in project/ for the students to open, or move it out of the package", name, written)
		default:
			w.add("%s: a workspace package holds only workspace.md, project/, grading/, image/ and the pictures the instructions use; move it out of the package, or into project/ if the students need it (.git, .DS_Store and other hidden files are left out)", name)
		}
	}
}

// project bundles project/, the starter files.
func (w *workspaceCompile) project() {
	switch mode, found := w.kinds["project"]; {
	case !found:
		w.add("project/ is missing: it holds the starter files, and it may be empty")
	case !mode.IsDir():
		w.add("project must be a folder")
	default:
		if bundle, ok := buildBundle(w.pkg, "project", w.add); ok {
			w.bundles.Starter = bundle
			w.exam.StarterBundle = bundle.Hash
		}
	}
}

// grading bundles grading/, the hidden tests, when the package has it.
func (w *workspaceCompile) grading() {
	mode, found := w.kinds["grading"]
	if !found {
		return
	}
	if !mode.IsDir() {
		w.add("grading must be a folder")
	} else if bundle, ok := buildBundle(w.pkg, "grading", w.add); ok {
		if reason := gradeProblem(w.pkg); reason != "" {
			w.add("grading/grade: %s", reason)
		} else {
			w.bundles.Grading = &bundle
			w.exam.GradingBundle = bundle.Hash
		}
	}
}

// image bundles image/, the build context of a per-exam image (Phase 7, decisions P7-2 to P7-5), when the package has it.
func (w *workspaceCompile) image() {
	mode, found := w.kinds["image"]
	if !found {
		return
	}
	if !mode.IsDir() {
		w.add("image must be a folder: it holds the Containerfile and the files it copies")
		return
	}
	bundle, ok := buildBundle(w.pkg, "image", w.add)
	if !ok {
		return
	}
	if warnings, ok := checkContainerfile(w.pkg, w.exam.Workspace.Image, !w.exam.Workspace.imageGiven, w.add); ok {
		w.bundles.Image = &bundle
		if w.exam.Workspace.ImageWarnings == nil || *w.exam.Workspace.ImageWarnings {
			w.bundles.ImageWarnings = warnings
		}
		w.exam.ImageBundle = bundle.Hash
	}
}

// readSource reads workspace.md, never more than the limit plus one byte.
func readSource(pkg fs.FS, name string) ([]byte, error) {
	file, err := pkg.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxWorkspaceSource+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxWorkspaceSource {
		return nil, fmt.Errorf("the file is larger than %d MiB", maxWorkspaceSource>>20)
	}
	return data, nil
}

// checkContainerfile reads image/Containerfile and applies the platform's rules to it (shared/containerfile, which the server and the
// runner apply again). It returns the warnings, and false when there are problems. image is the exam's course image, or "" when the exam has a base of
// its own (ownBase: the Containerfile may start FROM any image) or when the front
// matter did not give a usable one, which has been reported already.
func checkContainerfile(pkg fs.FS, image string, ownBase bool, add func(string, ...any)) ([]string, bool) {
	info, err := fs.Lstat(pkg, "image/Containerfile")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		add("image/Containerfile: missing: the image folder must hold a file called Containerfile (not Dockerfile) that starts with FROM the exam's course image, or FROM any base image when the front matter has no image:")
		return nil, false
	case err != nil:
		add("image/Containerfile: %v", err)
		return nil, false
	case !info.Mode().IsRegular():
		add("image/Containerfile: must be a regular file, not a folder or a link")
		return nil, false
	}
	if _, err := fs.Lstat(pkg, "image/ca.crt"); err == nil {
		add("image/ca.crt: this name is the host's certificate bundle, which the build lends to every Containerfile; rename your file")
		return nil, false
	}
	data, err := fs.ReadFile(pkg, "image/Containerfile")
	if err != nil {
		add("image/Containerfile: %v", err)
		return nil, false
	}
	if image == "" && !ownBase {
		// The front matter's image is wrong, and said so: there is nothing to compare the FROM with.
		return nil, false
	}
	found := containerfile.Check(string(data), image)
	for _, problem := range found.Problems {
		add("image/Containerfile %s", problem)
	}
	warnings := make([]string, 0, len(found.Warnings))
	for _, warning := range found.Warnings {
		warnings = append(warnings, "image/Containerfile "+warning)
	}
	return warnings, len(found.Problems) == 0
}

// gradeProblem says what is wrong with grading/grade: it must be a regular file the system can run.
func gradeProblem(pkg fs.FS) string {
	info, err := fs.Lstat(pkg, "grading/grade")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "missing: the grading folder must hold an executable file called grade that prints the results as JSON"
	case err != nil:
		return err.Error()
	case !info.Mode().IsRegular():
		return "must be a regular file, not a folder or a link"
	}
	data, err := fs.ReadFile(pkg, "grading/grade")
	if err != nil {
		return err.Error()
	}
	if info.Mode().Perm()&0o111 == 0 && !isProgram(data) {
		return "is not executable: begin the script with a #! line, or make it an ELF program, or set its executable bit"
	}
	return ""
}

// compileWorkspaceMarkdown reads the front matter and the body of workspace.md into exam. It returns the first name of every
// picture path the instructions use, so the caller can tell the pictures from what does not belong in the package.
func compileWorkspaceMarkdown(source []byte, pkg fs.FS, exam *WorkspaceExam, report func(int, string, ...any), add func(string, ...any)) map[string]bool {
	source = bytes.TrimPrefix(source, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(source) {
		add("workspace.md: the file is not UTF-8 text")
		return nil
	}
	front, body, frontLines, err := splitFrontMatter(source)
	if err != nil {
		add("workspace.md: %v", err)
		return nil
	}
	settings, workspace := parseWorkspaceFrontMatter(front, report)
	c := &compiler{frontLines: frontLines, report: report, ids: map[string]bool{}, slotIDs: map[string]bool{}, pictures: map[*ast.Image]string{}, assets: visibleAssets{pkg}, pictureRoots: map[string]bool{}}
	c.markdown = c.newMarkdown(false)

	remaining, items := extractTodos(body, frontLines, report)
	c.body = remaining
	content := WorkspaceContent{Instructions: c.workspaceBody()}
	for i, item := range items {
		content.Todos = append(content.Todos, c.todo(item, i+1))
	}
	switch {
	case len(items) == 0:
		report(frontLines+1, "the exam has no TODO items; list the tasks as [ ] items, one per line")
	case len(items) > maxTodos:
		report(items[maxTodos].line, "the exam has more than %d TODO items", maxTodos)
	}
	if total, ok := content.Points(); ok && settings.points != nil && !samePoints(total, *settings.points) {
		report(1, "the TODO items add up to %s points but the front matter says %s", formatPoints(total), formatPoints(*settings.points))
	}

	exam.Title = strings.TrimSpace(settings.exam.Title)
	exam.DurationSeconds = settings.exam.DurationSeconds
	exam.GraceSeconds = settings.exam.GraceSeconds
	exam.MinVolumePercent = settings.exam.MinVolumePercent
	exam.OpensAt, exam.ClosesAt = settings.exam.OpensAt, settings.exam.ClosesAt
	exam.Tools = settings.exam.Tools
	exam.Workspace = workspace
	exam.Content = content
	return c.pictureRoots
}

// visibleAssets is the folder a workspace exam's pictures are read from: the package, except the grading folder, whose files
// no student may see, not even as a picture in the instructions.
type visibleAssets struct{ pkg fs.FS }

var errGradingHidden = errors.New("the grading folder is never part of the exam text")

func (v visibleAssets) Open(name string) (fs.File, error) {
	if name == "grading" || strings.HasPrefix(name, "grading/") {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errGradingHidden}
	}
	return v.pkg.Open(name)
}

// parseWorkspaceFrontMatter reads the front matter of workspace.md. The keys it shares with question exams are read by the
// same code; the rest are the workspace's own.
func parseWorkspaceFrontMatter(lines []string, report func(int, string, ...any)) (settings, WorkspaceSettings) {
	var s settings
	workspace := WorkspaceSettings{Terminal: true, Ignore: DefaultIgnore(), Resources: Resources{CPU: DefaultCPU, MemoryMB: DefaultMemoryMB, DiskMB: DefaultDiskMB}}
	front := workspaceFront{workspace: &workspace, report: report}
	seen := readFrontMatter(lines, report, func(line int, key, value string) {
		if !s.common(line, key, value, report) {
			front.read(line, key, value)
		}
	})
	s.requireBasics(seen, report)
	// Whether there is an image is decided with the package's folders (an image/ folder with a Containerfile is an image of its own): CompileWorkspaceFS.
	workspace.imageGiven = seen["image"]
	return s, workspace
}

// workspaceFront reads the front matter keys that only a workspace exam has into workspace.
type workspaceFront struct {
	workspace *WorkspaceSettings
	report    func(int, string, ...any)
}

// read reads one key that question exams do not have, and reports a key no exam has.
func (f workspaceFront) read(line int, key, value string) {
	switch key {
	case "image":
		f.image(line, value)
	case "image_warnings":
		switch value {
		case "on":
			f.workspace.ImageWarnings = nil
		case "off":
			off := false
			f.workspace.ImageWarnings = &off
		default:
			f.report(line, "image_warnings must be on or off")
		}
	case "terminal":
		switch value {
		case "on":
			f.workspace.Terminal = true
		case "off":
			f.workspace.Terminal = false
		default:
			f.report(line, "terminal must be on or off")
		}
	case "run", "check":
		f.command(line, key, value)
	case "submit", "ignore":
		f.globs(line, key, value)
	case "resources":
		if resources, ok := parseResources(value, f.report, line); ok {
			f.workspace.Resources = resources
		}
	case "snapshot":
		f.snapshot(line, value)
	case "grade_timeout":
		f.gradeTimeout(line, value)
	case "navigation":
		f.report(line, "navigation is not allowed in a workspace exam: it is one page")
	default:
		f.report(line, "unknown front matter key %q", key)
	}
}

// image reads the name of the course image the exam runs on.
func (f workspaceFront) image(line int, value string) {
	switch {
	case value == "":
		f.report(line, "image needs the name of a course image, such as image: cbe/cpp20")
	case len(value) > maxImageNameBytes || !imagePattern.MatchString(value):
		f.report(line, "image must be the name of a course image, such as cbe/cpp20: lowercase words joined by / . _ or -, with no tag or digest (the server pins the version)")
	default:
		f.workspace.Image = value
	}
}

// command reads the command behind the Run or Check button.
func (f workspaceFront) command(line int, key, value string) {
	if reason := commandProblem(value); reason != "" {
		f.report(line, "%s %s", key, reason)
		return
	}
	if key == "run" {
		f.workspace.Run = value
	} else {
		f.workspace.Check = value
	}
}

// globs reads submit or ignore: one glob, or a bracketed list of them.
func (f workspaceFront) globs(line int, key, value string) {
	globs, ok := globList(key, value, f.report, line)
	if !ok {
		return
	}
	if key == "submit" {
		f.workspace.Submit = globs
	} else {
		f.workspace.Ignore = globs
	}
}

// snapshot reads how often the student's files are saved.
func (f workspaceFront) snapshot(line int, value string) {
	seconds, ok := wholeSeconds(value)
	if !ok || seconds < MinSnapshotSeconds || seconds > MaxSnapshotSeconds {
		f.report(line, "snapshot must be a length of time from %ds to %dm, such as snapshot: 30s", MinSnapshotSeconds, MaxSnapshotSeconds/60)
		return
	}
	f.workspace.SnapshotSeconds = &seconds
}

// gradeTimeout reads how long a grading run may take.
func (f workspaceFront) gradeTimeout(line int, value string) {
	seconds, ok := wholeSeconds(value)
	if !ok || seconds < MinGradeTimeoutSeconds || seconds > MaxGradeTimeoutSeconds {
		f.report(line, "grade_timeout must be a length of time from %ds to %dm, such as grade_timeout: 10m", MinGradeTimeoutSeconds, MaxGradeTimeoutSeconds/60)
		return
	}
	f.workspace.GradeTimeoutSeconds = &seconds
}

// commandProblem says what is wrong with the command behind a Run or Check button, or returns "".
func commandProblem(command string) string {
	switch {
	case strings.TrimSpace(command) == "":
		return "needs a command, such as make run"
	case len(command) > maxCommandBytes:
		return fmt.Sprintf("must be at most %d bytes", maxCommandBytes)
	case !utf8.ValidString(command) || strings.ContainsFunc(command, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return "must be one line of plain text"
	}
	return ""
}

// globList reads the value of submit or ignore: one glob, or a bracketed list of them.
func globList(key, value string, report func(int, string, ...any), line int) ([]string, bool) {
	globs, ok := listValue(value)
	if !ok {
		report(line, "%s=%s is not a list such as %s: [src/**, Makefile]", key, value, key)
		return nil, false
	}
	if len(globs) == 0 && key == "submit" {
		report(line, "submit is an empty list; leave it out to submit everything except what ignore names")
		return nil, false
	}
	if len(globs) > maxGlobs {
		report(line, "%s has more than %d patterns", key, maxGlobs)
		return nil, false
	}
	good := true
	for _, glob := range globs {
		if reason := validGlob(glob); reason != "" {
			report(line, "%s pattern %q %s", key, glob, reason)
			good = false
		}
	}
	if globs == nil {
		globs = []string{}
	}
	return globs, good
}

// parseResources reads resources: cpu=1, memory=1g, disk=100m, the same setting=value pairs as the calculator key.
func parseResources(value string, report func(int, string, ...any), line int) (Resources, bool) {
	resources := Resources{CPU: DefaultCPU, MemoryMB: DefaultMemoryMB, DiskMB: DefaultDiskMB}
	good := true
	seen := map[string]bool{}
	problem := func(format string, args ...any) {
		good = false
		report(line, "resources: "+format, args...)
	}
	if strings.TrimSpace(value) == "" {
		problem("needs settings such as resources: cpu=1, memory=1g, disk=100m")
		return resources, false
	}
	for _, pair := range splitSettings(value) {
		setting, rest, found := strings.Cut(pair, "=")
		setting, rest = strings.TrimSpace(setting), strings.TrimSpace(rest)
		if !found || setting == "" || rest == "" {
			problem("%q is not a setting=value pair such as cpu=1", strings.TrimSpace(pair))
			continue
		}
		if seen[setting] {
			problem("%s is set twice", setting)
			continue
		}
		seen[setting] = true
		switch setting {
		case "cpu":
			cpu, err := strconv.ParseFloat(rest, 64)
			if !cpuPattern.MatchString(rest) || err != nil || cpu < 0.1 || cpu > 64 {
				problem("cpu must be a number of cores from 0.1 to 64 with at most two decimals, such as cpu=1 or cpu=0.5")
				continue
			}
			resources.CPU = cpu
		case "memory", "disk":
			megabytes, ok := parseSize(rest)
			lowest, highest := 64, 64<<10
			if setting == "disk" {
				lowest, highest = 1, 100<<10
			}
			if !ok || megabytes < lowest || megabytes > highest {
				problem("%s must be a size in m or g from %s to %s, such as %s=%s", setting, sizeText(lowest), sizeText(highest), setting, map[string]string{"memory": "1g", "disk": "100m"}[setting])
				continue
			}
			if setting == "memory" {
				resources.MemoryMB = megabytes
			} else {
				resources.DiskMB = megabytes
			}
		default:
			problem("unknown setting %q; the settings are cpu, memory and disk", setting)
		}
	}
	return resources, good
}

// parseSize reads 512m or 1g as megabytes (1 g is 1024 m).
func parseSize(value string) (int, bool) {
	match := sizePattern.FindStringSubmatch(value)
	if match == nil {
		return 0, false
	}
	number, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, false
	}
	if strings.EqualFold(match[2], "g") {
		number <<= 10
	}
	return number, true
}

func sizeText(megabytes int) string {
	if megabytes%1024 == 0 {
		return fmt.Sprintf("%dg", megabytes>>10)
	}
	return fmt.Sprintf("%dm", megabytes)
}

// todoSource is a TODO item found in the body: the text after its checkbox, and the line it is on.
type todoSource struct {
	line int
	text string
}

// extractTodos takes the TODO items out of the body. A TODO item is a task-list item at the start of a line, with or without its
// leading dash: "- [ ] text" or "[ ] text". It becomes an empty line in the body, so every other line keeps its number and the
// instructions come out without the list. Lines inside a fenced code block are left alone. An item that does not start its line
// (indented, in a quote or numbered) is reported, so it is never silently shown as plain text.
func extractTodos(body []byte, frontLines int, report func(int, string, ...any)) ([]byte, []todoSource) {
	var items []todoSource
	lines := bytes.Split(body, []byte("\n"))
	fence, fenceLength := byte(0), 0
	for i, raw := range lines {
		line := strings.TrimRight(string(raw), "\r")
		number := frontLines + i + 1
		if fence != 0 {
			// A closing fence has at most three spaces before it and nothing but the fence character after them.
			trimmed := strings.TrimSpace(line)
			if len(line)-len(strings.TrimLeft(line, " ")) <= 3 && len(trimmed) >= fenceLength && strings.Trim(trimmed, string(fence)) == "" {
				fence = 0
			}
			continue
		}
		if match := fenceOpenPattern.FindStringSubmatch(line); match != nil {
			fence, fenceLength = match[1][0], len(match[1])
			continue
		}
		if match := todoPattern.FindStringSubmatch(line); match != nil {
			items = append(items, todoSource{line: number, text: strings.TrimSpace(match[1])})
			lines[i] = nil
			continue
		}
		if misplacedTodoPattern.MatchString(line) {
			report(number, "a TODO item must start its line, as [ ] text or - [ ] text, outside lists and quotes")
		}
	}
	return bytes.Join(lines, []byte("\n")), items
}

// workspaceBody renders the body, without its TODO items, as the instructions, and reports what a workspace exam may not hold:
// links, HTML, answer fields, answer blocks and a # heading.
func (c *compiler) workspaceBody() string {
	document := c.markdown.Parser().Parse(text.NewReader(c.body))
	var nodes []ast.Node
	for node := document.FirstChild(); node != nil; node = node.NextSibling() {
		nodes = append(nodes, node)
	}
	for _, node := range nodes {
		ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			c.forbid(n)
			switch n := n.(type) {
			case *ast.Image:
				c.workspacePicture(n)
			case *ast.FencedCodeBlock:
				if string(n.Language(c.body)) == "answer" {
					c.report(c.line(n), "answer blocks are not allowed in a workspace exam; the student's work is the files in /work")
				}
			case *ast.Heading:
				if n.Level == 1 {
					c.report(c.line(n), "use ## and ### for headings; the exam title belongs in the front matter")
				}
				ast.Walk(n, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
					if _, ok := child.(*ast.Image); ok && entering {
						c.report(c.line(n), "images cannot be in headings: a title is plain text; put the image in the text below")
					}
					return ast.WalkContinue, nil
				})
			}
			return ast.WalkContinue, nil
		})
	}
	return c.render(section{nodes: nodes})
}

// forbid reports a link, raw HTML or an answer field met in n.
func (c *compiler) forbid(n ast.Node) {
	switch n := n.(type) {
	case *ast.Link, *ast.AutoLink:
		c.report(c.line(n), "links are not allowed: following one would leave the exam window")
	case *ast.RawHTML, *ast.HTMLBlock:
		c.report(c.line(n), "HTML is not allowed in an exam file; use Markdown")
	case *blankNode:
		c.report(lineOf(c.body, n.offset, c.frontLines), "answer fields ({{name}}) are not allowed in a workspace exam; they belong to question exams")
	}
}

// workspacePicture reads a picture of the instructions from next to workspace.md. A picture cannot come from the grading folder.
func (c *compiler) workspacePicture(n *ast.Image) {
	if name, err := pictureName(n.Destination); err == nil {
		c.pictureRoots[strings.SplitN(name, "/", 2)[0]] = true
		if name == "grading" || strings.HasPrefix(name, "grading/") {
			c.report(c.line(n), "image %q: pictures cannot come from the grading folder, whose files students never see", abbreviatedName(name))
			return
		}
	}
	c.picture(n)
}

// todo reads one TODO item: the {#id points=N} at the end of its line, then its text as inline Markdown.
func (c *compiler) todo(item todoSource, position int) Todo {
	todo := Todo{ID: "t" + strconv.Itoa(position)}
	body := item.text
	if match := attributesPattern.FindStringSubmatchIndex(body); match != nil && !strings.HasSuffix(body[:match[0]], "{") {
		attributes := body[match[2]:match[3]]
		body = body[:match[0]]
		reader := text.NewReader([]byte(attributes))
		parsed, ok := parser.ParseAttributes(reader)
		reader.SkipSpaces()
		switch {
		case ok && len(parsed) == 0 && reader.Peek() == text.EOF:
			// "{}" is text, not attributes: leave it where it is.
			body = item.text
		case !ok || reader.Peek() != text.EOF:
			c.report(item.line, "the attributes at the end of the TODO item could not be read; write them like {#t1 points=10}")
		}
		for _, attribute := range parsed {
			switch name := string(attribute.Name); name {
			case "id":
				value, _ := attribute.Value.([]byte)
				todo.ID = string(value)
			case "points":
				value, isNumber := attribute.Value.(float64)
				if !isNumber || !(value > 0) || value > maxPoints {
					c.report(item.line, "points must be a positive number, such as points=10")
					continue
				}
				todo.Points = &value
			default:
				c.report(item.line, "unknown TODO attribute %q; only #id and points are allowed", name)
			}
		}
	}
	if !namePattern.MatchString(todo.ID) {
		c.report(item.line, "TODO id %q may only use letters, digits, _ and -, at most 64 characters", todo.ID)
	} else if c.ids[todo.ID] {
		c.report(item.line, "TODO id %q is already used by another item", todo.ID)
	}
	c.ids[todo.ID] = true
	todo.TextHTML = c.todoText(strings.TrimSpace(body), item.line)
	return todo
}

// todoText renders the text of a TODO item as an inline HTML fragment. The item is one line of Markdown text: no pictures,
// links, HTML or answer fields, and no block such as a heading, a list or a quote.
func (c *compiler) todoText(source string, line int) string {
	if source == "" {
		c.report(line, "the TODO item has no text")
		return ""
	}
	sub := &compiler{body: []byte(source), frontLines: line - 1, report: c.report, markdown: c.markdown, pictures: map[*ast.Image]string{}, ids: map[string]bool{}, slotIDs: map[string]bool{}}
	document := c.markdown.Parser().Parse(text.NewReader(sub.body))
	first := document.FirstChild()
	if _, isParagraph := first.(*ast.Paragraph); !isParagraph || first.NextSibling() != nil {
		c.report(line, "a TODO item is one line of text without a heading, list, quote or code block")
		return ""
	}
	ast.Walk(document, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		sub.forbid(n)
		if _, isImage := n.(*ast.Image); isImage {
			c.report(line, "images cannot be in a TODO item; put them in the instructions")
		}
		return ast.WalkContinue, nil
	})
	var out bytes.Buffer
	if err := c.markdown.Renderer().Render(&out, sub.body, document); err != nil {
		c.report(line, "the TODO item could not be rendered: %v", err)
		return ""
	}
	html := strings.TrimSpace(out.String())
	html = strings.TrimSuffix(strings.TrimPrefix(html, "<p>"), "</p>")
	if len(html) > maxTodoBytes {
		c.report(line, "the TODO item is longer than %d bytes", maxTodoBytes)
	}
	return html
}

const maxTodoBytes = 2048
