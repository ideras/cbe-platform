package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const quiz = "---\ntitle: Quiz\nduration: 30m\ncalculator: mode=[scientific], angle=deg\n---\n## One {points=4}\n\nTop: {{top}}\n\n" +
	"### a. First {points=2}\n\n{{a1}}\n\n### b. Second {points=2}\n\n{{b1}} and {{b2}}\n\n## Two {points=1}\n\n{{last}}\n"

// writeFile writes a file of the test, and returns its path.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// The summary of a question exam: its title and settings, the calculator, each exercise and item with its points and answer fields, and
// the total.
func TestRunSummarizesAQuestionExam(t *testing.T) {
	path := writeFile(t, t.TempDir(), "quiz.md", quiz)
	var code int
	output := captureStdout(t, func() { code = run(path, false, "") })
	want := "Quiz\n" +
		"  30 min, navigation free, 5 answer fields\n" +
		"  calculator: scientific · degrees\n" +
		"  1    One [4 pts]\n" +
		"         1.top (blank)\n" +
		"    1a   a. First [2 pts]\n" +
		"           1a.a1 (blank)\n" +
		"    1b   b. Second [2 pts]\n" +
		"           1b.b1 (blank)\n" +
		"           1b.b2 (blank)\n" +
		"  2    Two [1 pts]\n" +
		"         2.last (blank)\n" +
		"  total: 5 points\n"
	if code != 0 || output != want {
		t.Errorf("run = %d:\n%s\nwant:\n%s", code, output, want)
	}
}

func TestRunFillsInAQuestionExam(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "quiz.md", quiz)
	answers := writeFile(t, dir, "answers.json", `{"1.top": "seven"}`)
	var code int
	output := captureStdout(t, func() { code = run(path, false, answers) })
	if code != 0 || !strings.HasPrefix(output, "---\ntitle: Quiz\n") || !strings.Contains(output, "Top: `seven`\n") {
		t.Errorf("run -fill = %d:\n%s", code, output)
	}
	notJSON := writeFile(t, dir, "bad.json", "[")
	stderr := captureStderr(t, func() { code = run(path, false, notJSON) })
	if code != 1 || !strings.Contains(stderr, "bad.json: not a JSON object of slot ID to answer") {
		t.Errorf("run -fill with answers that are not JSON = %d, %q", code, stderr)
	}
}

func TestRunSaysWhenTheExamCannotBeRead(t *testing.T) {
	var code int
	stderr := captureStderr(t, func() { code = run(filepath.Join(t.TempDir(), "none.md"), false, "") })
	if code != 1 || stderr == "" {
		t.Errorf("run of a file that is not there = %d, %q", code, stderr)
	}
}

// A package with a base image of its own says so, and so does its image bundle; a package with a calculator names it.
func TestRunSummarizesAPackageWithItsOwnBaseAndACalculator(t *testing.T) {
	var code int
	output := captureStdout(t, func() { code = run("../../../../testdata/workspace/lab-listas-own-base", false, "") })
	for _, want := range []string{"  workspace exam, 120 min, a base image of its own (image/Containerfile), terminal on\n",
		" (the exam's own image, built from the base its Containerfile names before it is published)\n"} {
		if code != 0 || !strings.Contains(output, want) {
			t.Errorf("run = %d, and the summary lacks %q:\n%s", code, want, output)
		}
	}
	dir := t.TempDir()
	writeFile(t, dir, "workspace.md", "---\ntitle: Lab\nduration: 1h\nimage: cbe/cpp20\ncalculator: mode=[programmer]\n---\n[ ] Do it\n")
	writeFile(t, dir, "project/main.c", "int main(void) { return 0; }\n")
	output = captureStdout(t, func() { code = run(dir, false, "") })
	want := "Lab\n  workspace exam, 60 min, image cbe/cpp20, terminal on\n  calculator: programmer\n  resources: 1 cpu, 1024 MiB memory, 100 MiB disk\n  t1   Do it\n"
	if code != 0 || !strings.HasPrefix(output, want) {
		t.Errorf("run = %d:\n%s\nwant it to start with:\n%s", code, output, want)
	}
}

func TestRunSaysWhenTheBundlesCannotBeWritten(t *testing.T) {
	blocked := writeFile(t, t.TempDir(), "file", "")
	var code int
	var output string
	stderr := captureStderr(t, func() {
		output = captureStdout(t, func() { code = runWith(example, false, "", filepath.Join(blocked, "out")) })
	})
	if code != 1 || stderr == "" || output != "" {
		t.Errorf("runWith = %d, stderr %q, stdout %q", code, stderr, output)
	}
}
