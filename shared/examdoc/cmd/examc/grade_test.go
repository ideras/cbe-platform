//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"exam-platform/shared/examdoc"
)

// writeFiles writes files, by their path under dir, and returns dir. A file that starts with #! is made executable.
func writeFiles(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(content, "#!") {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// gradedPackage is a package whose grade is the shell script given.
func gradedPackage(t *testing.T, grade string) string {
	t.Helper()
	return writeFiles(t, t.TempDir(), map[string]string{
		"workspace.md":   "---\ntitle: Lab\nduration: 1h\nimage: cbe/c17\nsubmit: [src/**, notes.txt]\nignore: [**/*.o]\n---\n\nWork.\n\n[ ] One {#t1 points=10}\n[ ] Two {#t2 points=5}\n",
		"project/src/a":  "starter a\n",
		"project/src/b":  "starter b\n",
		"project/README": "not submitted\n",
		"grading/grade":  "#!/bin/sh\n" + grade,
		"grading/secret": "hidden\n",
	})
}

// grade gets what the server gives it: the starter with the student's files on top, only those the exam submits, in its working folder, with
// the grading folder beside it. What the student reads is printed.
func TestGradeRunsOnTheStarterWithTheFilesOfTheFolder(t *testing.T) {
	lab := gradedPackage(t, `echo "to the proctor" >&2
[ "$HOME" = "$PWD" ] && [ "$WORK" = "$PWD" ] && [ "$CBE_GRADING" = 1 ] && [ -f "$(dirname "$0")/secret" ] || exit 9
files=$(find . -type f | sort | tr '\n' ' ')
printf '{"t1": {"passed": true, "points": 10, "log": "%s", "details": [{"kind": "code", "text": "%s", "lang": "c"}, {"kind": "note", "text": "a\\nb", "tone": "info"}]},' "$files" "$(cat src/a src/b | tr '\n' ' ')"
printf ' "t2": {"passed": false, "points": 2, "log": "", "details": []}}'
`)
	work := writeFiles(t, t.TempDir(), map[string]string{"src/a": "mine\n", "src/a.o": "object", "notes.txt": "n", "extra": "x"})
	var code int
	var stderr string
	output := captureStdout(t, func() { stderr = captureStderr(t, func() { code = runGrade(lab, work) }) })
	if code != 0 || stderr != "to the proctor\n" {
		t.Fatalf("code %d, standard error %q\n%s", code, stderr, output)
	}
	for _, want := range []string{"submitted 3; left out by submit or ignore: README, extra, src/a.o\n", "t1: passed, 10 of 10 points\n  log          ./notes.txt ./src/a ./src/b",
		"  code c       mine starter b", "  note info    a\n               b\n", "t2: not passed, 2 of 5 points\ntotal: 12 of 15 points in "} {
		if !strings.Contains(output, want) {
			t.Errorf("the output lacks %q:\n%s", want, output)
		}
	}
	if data, err := os.ReadFile(filepath.Join(lab, "project/src/a")); err != nil || string(data) != "starter a\n" {
		t.Errorf("the package was changed: %q %v", data, err)
	}
}

// What the server would fail, or would leave out, is said, and the exit code is 1.
func TestGradeSaysWhatTheServerWouldNotTake(t *testing.T) {
	for name, test := range map[string]struct{ grade, stdout, stderr string }{
		"noise before the JSON": {`echo building; echo '{}'`, "", "the run fails (malformed): what grade printed is not one JSON object"},
		"an exit code":          {`exit 3`, "", "the run fails (crash): grade ended with exit status 3"},
		"too much output":       {`head -c 300000 /dev/zero`, "", "grade printed 300000 bytes, and the server keeps 262144"},
		"a result that is missing and one too many": {`echo '{"t1": {"passed": true, "log": "ok"}, "t7": {"passed": true, "details": []}}'`,
			"note: t1 has no details, so the student's report is made from its log\n", "t7: the exam has no TODO item with this ID, so its points do not count\nt2: grade gave it no result\n"},
		"details the server leaves out": {`echo '{"t1": {"passed": true, "details": [{"kind": "note", "text": "a"}]}, "t2": {"passed": true, "details": []}}'`,
			"t1: passed, 10 of 10 points\n", `t1: its details are left out: block 1 of "details" is a note with the "tone" ""`},
		"a path of the hidden tests": {`printf '{"t1": {"passed": true, "details": [{"kind": "output", "text": "%s/x.c:3: error"}]}}' "$(dirname "$0")"`,
			"note: the details of t1 name a file of grading/", "t2: grade gave it no result"},
	} {
		t.Run(name, func(t *testing.T) {
			lab := gradedPackage(t, test.grade+"\n")
			var code int
			var stderr string
			output := captureStdout(t, func() { stderr = captureStderr(t, func() { code = runGrade(lab, filepath.Join(lab, "project")) }) })
			if code != 1 || !strings.Contains(stderr, test.stderr) || !strings.Contains(output, test.stdout) {
				t.Errorf("code %d\nstdout %s\nstderr %s", code, output, stderr)
			}
		})
	}
}

// grade is stopped with the programs it started, at its time and when it leaves one running.
func TestGradeIsStoppedWithWhatItStarted(t *testing.T) {
	alive := filepath.Join(t.TempDir(), "alive")
	loop := `(while :; do echo x >> "` + alive + `"; sleep 0.05; done) `
	lab := gradedPackage(t, loop+"\n")
	exam, bundles, err := examdoc.CompileWorkspaceDir(lab)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	captureStdout(t, func() { err = tryGrade(exam, bundles, filepath.Join(lab, "project"), 200*time.Millisecond) })
	if err == nil || !strings.Contains(err.Error(), "the run fails (timeout): grade did not finish within 200ms") || time.Since(start) > 15*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
	left := gradedPackage(t, loop+`>/dev/null 2>&1 &
sleep 0.2; echo '{"t1": {"passed": true, "details": []}, "t2": {"passed": true, "details": []}}'
`)
	captureStdout(t, func() {
		if code := runGrade(left, filepath.Join(left, "project")); code != 0 {
			t.Errorf("a grade that leaves a program running: code %d", code)
		}
	})
	size := func() int64 {
		info, err := os.Stat(alive)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	before := size()
	time.Sleep(300 * time.Millisecond)
	if after := size(); after != before {
		t.Errorf("a program that grade started is still running: %d bytes, then %d", before, after)
	}
}

func TestGradeNeedsAPackageWithAGradeAndAFolder(t *testing.T) {
	lab := gradedPackage(t, "echo '{}'\n")
	noGrading := gradedPackage(t, "")
	if err := os.RemoveAll(filepath.Join(noGrading, "grading")); err != nil {
		t.Fatal(err)
	}
	broken := writeFiles(t, gradedPackage(t, ""), map[string]string{"workspace.md": "no front matter"})
	for name, test := range map[string]struct {
		lab, folder string
		code        int
		want        string
	}{
		"a question exam":   {writeFiles(t, t.TempDir(), map[string]string{"exam.md": "x"}) + "/exam.md", lab, 2, "-grade is for workspace packages"},
		"no grading folder": {noGrading, lab, 1, "the package has no grading folder"},
		"a broken package":  {broken, lab, 1, "cannot be imported"},
		"a missing folder":  {lab, filepath.Join(lab, "none"), 1, "no such file"},
		"a file":            {lab, filepath.Join(lab, "workspace.md"), 1, "is not a folder"},
	} {
		var code int
		stderr := captureStderr(t, func() { captureStdout(t, func() { code = runGrade(test.lab, test.folder) }) })
		if code != test.code || !strings.Contains(stderr, test.want) {
			t.Errorf("%s: code %d, %q", name, code, stderr)
		}
	}
}
