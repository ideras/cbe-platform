// Package containerfile reads the Containerfile of a workspace exam's `image/` folder and says what is wrong with it for this platform
// (decisions P7-3 to P7-5): the compiler checks it when a package is built, the exam server when one is imported, and the runner when
// the image is built, all with this one code, so they agree.
//
// It is not a full Dockerfile parser. It reads what the rules need (instructions, their flags, the arguments of FROM and RUN) and leaves
// everything else to the builder, which says what it does not understand when the build runs.
package containerfile

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// MaxBytes is the largest Containerfile that is read.
const MaxBytes = 256 << 10

// Instruction is one instruction of a Containerfile: the lines it was written on, with its continuations joined.
type Instruction struct {
	// Line and EndLine are the first and last line of the instruction, counted from 1.
	Line, EndLine int
	// Command is the instruction's name in capitals: FROM, RUN, COPY...
	Command string
	// Flags are the options before the arguments (`--network=host`), as written.
	Flags []string
	// Args is the rest, on one line (a heredoc's body, when there is one, follows after a line break).
	Args string
}

var commands = map[string]bool{"FROM": true, "RUN": true, "CMD": true, "LABEL": true, "MAINTAINER": true, "EXPOSE": true, "ENV": true, "ADD": true,
	"COPY": true, "ENTRYPOINT": true, "VOLUME": true, "USER": true, "WORKDIR": true, "ARG": true, "ONBUILD": true, "STOPSIGNAL": true,
	"HEALTHCHECK": true, "SHELL": true}

// flagged are the instructions whose leading --options are read apart from their arguments.
var flagged = map[string]bool{"FROM": true, "RUN": true, "COPY": true, "ADD": true, "HEALTHCHECK": true}

var heredoc = regexp.MustCompile(`<<(-?)(?:"([A-Za-z0-9_]+)"|'([A-Za-z0-9_]+)'|([A-Za-z_][A-Za-z0-9_]*))`)

// escape is the character that ends a line that goes on: only the backslash is supported (# escape= cannot change it).
const escape = "\\"

// Parse reads the instructions of a Containerfile. It fails only on text that cannot be an instruction at all.
func Parse(text string) ([]Instruction, error) {
	if len(text) > MaxBytes {
		return nil, fmt.Errorf("the Containerfile is larger than %d KiB", MaxBytes>>10)
	}
	if strings.ContainsRune(text, 0) {
		return nil, fmt.Errorf("the Containerfile has a null byte: it is not text")
	}
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if err := checkDirectives(lines); err != nil {
		return nil, err
	}
	var out []Instruction
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		in, last, err := readInstruction(lines, i)
		if err != nil {
			return nil, err
		}
		i = last
		out = append(out, in)
	}
	return out, nil
}

// checkDirectives reads the parser directives, the comments at the top of the file (`# escape=`), and refuses an escape
// character other than the backslash.
func checkDirectives(lines []string) error {
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "#") {
			return nil
		}
		name, value, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(trimmed, "#")), "=")
		if ok && strings.EqualFold(strings.TrimSpace(name), "escape") {
			if v := strings.TrimSpace(value); v != escape {
				return fmt.Errorf("line %d: only the backslash can end a line that goes on (# escape=%s is not supported)", i+1, v)
			}
		}
	}
	return nil
}

// readInstruction reads the instruction that starts at lines[start]: its continuation lines, its flags and its here-documents.
// It returns the instruction and the index of its last line.
func readInstruction(lines []string, start int) (Instruction, int, error) {
	joined, i := joinContinuations(lines, start)
	name, rest, _ := strings.Cut(joined, " ")
	if name = strings.ToUpper(strings.TrimSpace(name)); name == "" {
		return Instruction{}, i, fmt.Errorf("line %d: not an instruction", start+1)
	}
	in := Instruction{Line: start + 1, Command: name}
	rest = strings.TrimSpace(rest)
	if flagged[name] {
		in.Flags, rest = splitFlags(rest)
	}
	if name == "RUN" || name == "COPY" || name == "ADD" {
		var err error
		if rest, i, err = readHeredocs(lines, i, start, rest); err != nil {
			return Instruction{}, i, err
		}
	}
	in.EndLine = i + 1
	in.Args = rest
	return in, i, nil
}

// joinContinuations joins the line at lines[i] with the lines it goes on in. A line that ends with the escape character goes on
// in the next one; comments and empty lines between are skipped. It returns the joined text and the index of the last line.
func joinContinuations(lines []string, i int) (string, int) {
	joined := strings.TrimSpace(lines[i])
	for strings.HasSuffix(joined, escape) && i+1 < len(lines) {
		joined = strings.TrimSpace(strings.TrimSuffix(joined, escape))
		for i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			i++
			if next == "" || strings.HasPrefix(next, "#") {
				continue
			}
			joined += " " + next
			break
		}
	}
	return strings.TrimSuffix(strings.TrimSpace(joined), escape), i
}

// splitFlags takes the leading --options off an instruction's arguments.
func splitFlags(rest string) ([]string, string) {
	var flags []string
	for strings.HasPrefix(rest, "--") {
		flag, tail, _ := strings.Cut(rest, " ")
		flags = append(flags, flag)
		rest = strings.TrimSpace(tail)
	}
	return flags, rest
}

// readHeredocs adds the body of each here-document the arguments open, the lines after lines[i] up to the word that ends it. It
// returns the arguments with the bodies and the index of the last line read.
func readHeredocs(lines []string, i, start int, rest string) (string, int, error) {
	for _, m := range heredoc.FindAllStringSubmatch(rest, -1) {
		word := m[2] + m[3] + m[4]
		body, last, closed := heredocBody(lines, i, word, m[1] == "-")
		i = last
		if !closed {
			return "", i, fmt.Errorf("line %d: the here-document %s is never closed", start+1, word)
		}
		rest += "\n" + strings.Join(body, "\n")
	}
	return rest, i, nil
}

// heredocBody returns the lines after lines[i] up to the one that is word (with its leading tabs taken off, for <<-), the index
// of that line, and whether it was found.
func heredocBody(lines []string, i int, word string, stripTabs bool) ([]string, int, bool) {
	body := []string{}
	for i+1 < len(lines) {
		i++
		line := lines[i]
		if stripTabs {
			line = strings.TrimLeft(line, "\t")
		}
		if line == word {
			return body, i, true
		}
		body = append(body, lines[i])
	}
	return body, i, false
}

// Result is what Check found: Problems stop the package from being imported or built, Warnings are said and nothing more. Each begins
// with "line N: ".
type Result struct {
	Problems []string
	Warnings []string
	// Digest is the digest the file writes after the course image (`sha256:` and 64 hex), or "" when it writes none.
	Digest string
	// Stages is the number of stages (FROM lines) of the file.
	Stages int
}

var (
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	stagePattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
)

// Check says what is wrong with a Containerfile for an exam whose course image is image (`cbe/cpp20`), and what to warn about. An image of ""
// is an exam with a base of its own (decision D-CB-1): every FROM may name any image, or an earlier stage, and the runner adds the agent
// and the rest of the contract after the file's last stage (internal/runner/finalize.go).
func Check(text, image string) Result {
	instructions, err := Parse(text)
	if err != nil {
		return Result{Problems: []string{err.Error()}}
	}
	c := &checker{
		image:      image,
		snapshot:   strings.Contains(text, "snapshot.ubuntu.com") || strings.Contains(text, "snapshot.debian.org"),
		stages:     []string{},
		seenDigest: map[string]bool{},
	}
	for _, in := range instructions {
		c.instruction(in)
	}
	if c.r.Stages == 0 && len(c.r.Problems) == 0 {
		c.problem(1, "a Containerfile starts with FROM %s", baseName(image))
	}
	if len(c.seenDigest) > 1 {
		c.problem(1, "the FROM lines write different digests of %s: they must all be the one the build pins", image)
	}
	return c.r
}

// checker is one Check: the result so far, the stages met, the digests the FROM lines write, and whether the file installs
// from a dated snapshot of its distribution.
type checker struct {
	r          Result
	image      string
	snapshot   bool
	stages     []string
	seenDigest map[string]bool
}

// problem records a problem, up to 50.
func (c *checker) problem(line int, format string, args ...any) {
	if len(c.r.Problems) < 50 {
		c.r.Problems = append(c.r.Problems, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}
}

// warn records a warning, up to 50.
func (c *checker) warn(line int, format string, args ...any) {
	if len(c.r.Warnings) < 50 {
		c.r.Warnings = append(c.r.Warnings, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}
}

// instruction applies the rules to one instruction.
func (c *checker) instruction(in Instruction) {
	if !commands[in.Command] {
		c.problem(in.Line, "%s is not a Containerfile instruction", truncate(in.Command, 30))
		return
	}
	if c.r.Stages == 0 && in.Command != "FROM" && in.Command != "ARG" {
		c.problem(in.Line, "%s comes before the first FROM: a Containerfile starts with FROM %s", in.Command, baseName(c.image))
		return
	}
	switch in.Command {
	case "FROM":
		c.from(in)
	case "VOLUME":
		c.problem(in.Line, "VOLUME is not allowed: a volume would be writable in a container whose files are meant to be read-only; students write in /work")
	case "ONBUILD":
		c.problem(in.Line, "ONBUILD is not allowed")
	case "RUN":
		checkRun(in, c.stages, c.snapshot, c.problem, c.warn)
	case "COPY", "ADD":
		checkCopy(in, c.stages, c.problem, c.warn)
	}
}

// from checks a FROM, counts its stage, and keeps the digest it writes after the course image.
func (c *checker) from(in Instruction) {
	name := checkFrom(in, c.image, c.stages, c.problem, c.warn)
	c.r.Stages++
	c.stages = append(c.stages, name)
	if digest := fromDigest(in, c.image); digest != "" {
		c.seenDigest[digest] = true
		if c.r.Digest == "" {
			c.r.Digest = digest
		}
	}
}

// fromImage returns the image and the stage name of a FROM instruction.
func fromParts(in Instruction) (ref, as string, ok bool) {
	fields := strings.Fields(in.Args)
	switch {
	case len(fields) == 1:
		return fields[0], "", true
	case len(fields) == 3 && strings.EqualFold(fields[1], "AS"):
		return fields[0], fields[2], true
	}
	return "", "", false
}

func fromDigest(in Instruction, image string) string {
	ref, _, ok := fromParts(in)
	if !ok {
		return ""
	}
	if name, digest, found := strings.Cut(ref, "@"); found && name == image && digestPattern.MatchString(digest) {
		return digest
	}
	return ""
}

// baseName is what a FROM names in a message: the course image, or, for an exam with a base of its own, any image.
func baseName(image string) string {
	if image == "" {
		return "the base image (FROM python:3.12-slim)"
	}
	return image
}

// referencePattern is an image reference: an optional registry (with a port), a name of lower case words, an optional tag and an optional digest.
var referencePattern = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?(?::[0-9]{1,5})?/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(?:@sha256:[0-9a-f]{64})?$`)

func checkFrom(in Instruction, image string, stages []string, problem func(int, string, ...any), warn func(int, string, ...any)) string {
	if len(in.Flags) > 0 {
		problem(in.Line, "FROM takes no options here (%s)", truncate(in.Flags[0], 30))
	}
	ref, as, ok := fromParts(in)
	if !ok {
		problem(in.Line, "FROM must be written FROM %s or FROM %s AS name", baseName(image), baseName(image))
		return ""
	}
	if as != "" && !stagePattern.MatchString(as) {
		problem(in.Line, "the stage name %q must be letters, digits, . _ or -, starting with a letter", truncate(as, 30))
	}
	name := strings.ToLower(as)
	for _, earlier := range stages {
		if earlier != "" && strings.EqualFold(earlier, ref) {
			return name
		}
	}
	if image == "" {
		checkOwnBase(in, ref, problem, warn)
		return name
	}
	base, digest, hasDigest := strings.Cut(ref, "@")
	switch {
	case strings.Contains(ref, "$"):
		problem(in.Line, "FROM cannot use a variable: it names the course image %s as it is", image)
	case base == image && !hasDigest:
	case base == image && digestPattern.MatchString(digest):
	case base == image:
		problem(in.Line, "the digest after %s must be sha256: and 64 hexadecimal digits", image)
	case strings.HasPrefix(base, image+":"):
		problem(in.Line, "write the course image without a tag: FROM %s (the build pins the version of the image the server has)", image)
	default:
		problem(in.Line, "FROM %s: the only image a workspace exam's Containerfile may start from is the exam's own course image, %s, or an earlier stage of the same file", truncate(ref, 60), image)
	}
	return name
}

// checkOwnBase judges a FROM of an exam that has a base of its own: any image reference, written plainly. An image with no digest is a warning: the
// tag can name another image tomorrow, and a rebuild would not be the image the exam was tried with.
func checkOwnBase(in Instruction, ref string, problem func(int, string, ...any), warn func(int, string, ...any)) {
	switch {
	case strings.Contains(ref, "$"):
		problem(in.Line, "FROM cannot use a variable: write the image it names")
	case ref == "scratch":
		warn(in.Line, "FROM scratch has no shell, which the terminals of the students need: the image will be refused unless a later stage adds one")
	case !referencePattern.MatchString(ref):
		problem(in.Line, "FROM %s is not an image reference (registry/name:tag or name@sha256:…, lower case)", truncate(ref, 60))
	case !strings.Contains(ref, "@sha256:"):
		warn(in.Line, "FROM %s has no digest: the tag can name another image later, and a rebuild would not be the image the exam was tried with; write FROM %s@sha256:… (podman image inspect --format '{{.Digest}}' %s)", truncate(ref, 60), truncate(ref, 60), truncate(ref, 60))
	}
}

// option returns the value of --name=value among flags.
func option(flags []string, name string) (string, bool) {
	for _, flag := range flags {
		if key, value, ok := strings.Cut(flag, "="); ok && key == "--"+name {
			return value, true
		}
		if flag == "--"+name {
			return "", true
		}
	}
	return "", false
}

func isStage(ref string, stages []string) bool {
	if index := strings.TrimSpace(ref); index != "" && strings.Trim(index, "0123456789") == "" {
		var n int
		fmt.Sscanf(index, "%d", &n)
		return n < len(stages)
	}
	for _, name := range stages {
		if name != "" && strings.EqualFold(name, ref) {
			return true
		}
	}
	return false
}

func checkRun(in Instruction, stages []string, snapshot bool, problem func(int, string, ...any), warn func(int, string, ...any)) {
	for _, flag := range in.Flags {
		key, value, _ := strings.Cut(flag, "=")
		switch key {
		case "--network":
			if value != "default" && value != "none" {
				problem(in.Line, "RUN --network=%s is not allowed: only default (the build's own network) and none; host would let the build reach the services of the machine", truncate(value, 30))
			}
		case "--security":
			problem(in.Line, "RUN --security is not allowed")
		case "--mount":
			for _, part := range strings.Split(value, ",") {
				if k, v, ok := strings.Cut(part, "="); ok && k == "from" && !isStage(v, stages) {
					problem(in.Line, "RUN --mount …,from=%s: it can only name an earlier stage of this file", truncate(v, 40))
				}
			}
		}
	}
	args := in.Args
	if strings.HasPrefix(args, "[") {
		var words []string
		if json.Unmarshal([]byte(args), &words) == nil {
			args = strings.Join(words, " ")
		}
	}
	for _, finding := range unpinned(args, snapshot) {
		warn(in.Line, "%s", finding)
	}
}

func checkCopy(in Instruction, stages []string, problem func(int, string, ...any), warn func(int, string, ...any)) {
	if from, ok := option(in.Flags, "from"); ok && !isStage(from, stages) {
		problem(in.Line, "%s --from=%s: it can only name an earlier stage of this file, not another image", in.Command, truncate(from, 40))
	}
	if in.Command != "ADD" {
		return
	}
	if _, checked := option(in.Flags, "checksum"); checked {
		return
	}
	for _, word := range strings.Fields(in.Args) {
		if strings.Contains(word, "://") || strings.HasPrefix(word, "git@") {
			warn(in.Line, "ADD %s downloads something with no checksum: add --checksum=sha256:… so a rebuild gets the same file", truncate(word, 60))
			return
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Pin rewrites every FROM that names the course image to ref, the image's full reference with its digest, and returns the new text. It
// is for a Containerfile that Check accepted; the line numbers do not change.
func Pin(text, image, ref string) (string, error) {
	instructions, err := Parse(text)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\xef\xbb\xbf"), "\r\n", "\n"), "\n")
	for _, in := range instructions {
		if in.Command != "FROM" {
			continue
		}
		name, as, ok := fromParts(in)
		if !ok {
			continue
		}
		if base, _, _ := strings.Cut(name, "@"); base != image {
			continue
		}
		replacement := "FROM " + ref
		if as != "" {
			replacement += " AS " + as
		}
		// The instruction's other lines (a FROM that was continued) become empty ones, so the numbering stays.
		lines[in.Line-1] = replacement
		for l := in.Line; l < in.EndLine; l++ {
			lines[l] = ""
		}
	}
	return strings.Join(lines, "\n"), nil
}

// Reference is the image a FROM names, taken apart: Registry is where it is pulled from (docker.io when the reference names none), Repository
// what it is called there, Tag and Digest as written.
type Reference struct {
	Line       int
	Text       string
	Registry   string
	Repository string
	Tag        string
	Digest     string
}

// References are the images the file pulls: its FROM lines that name an image and not an earlier stage, in the order they are written. The
// runner keeps to the registries its administrator allows by them.
func References(text string) []Reference {
	instructions, err := Parse(text)
	if err != nil {
		return nil
	}
	var out []Reference
	var stages []string
	for _, in := range instructions {
		if in.Command != "FROM" {
			continue
		}
		ref, as, ok := fromParts(in)
		if !ok {
			continue
		}
		isStage := false
		for _, earlier := range stages {
			if earlier != "" && strings.EqualFold(earlier, ref) {
				isStage = true
			}
		}
		stages = append(stages, strings.ToLower(as))
		if isStage || ref == "scratch" {
			continue
		}
		out = append(out, splitReference(in.Line, ref))
	}
	return out
}

func splitReference(line int, ref string) Reference {
	r := Reference{Line: line, Text: ref}
	rest := ref
	if name, digest, found := strings.Cut(rest, "@"); found {
		rest, r.Digest = name, digest
	}
	registry, path := "docker.io", rest
	if head, tail, found := strings.Cut(rest, "/"); found && (strings.ContainsAny(head, ".:") || head == "localhost") {
		registry, path = strings.ToLower(head), tail
	}
	// The tag is after the last colon of the last path element.
	if colon := strings.LastIndex(path, ":"); colon > strings.LastIndex(path, "/") {
		path, r.Tag = path[:colon], path[colon+1:]
	}
	if registry == "docker.io" && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	r.Registry, r.Repository = registry, path
	return r
}
