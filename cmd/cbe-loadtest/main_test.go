package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The tests run the command as a program: the test binary is started again with this variable set, and runs main instead of the tests.
func TestMain(m *testing.M) {
	if os.Getenv("CBE_LOADTEST_AS_COMMAND") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// command runs cbe-loadtest with these arguments.
func command(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "CBE_LOADTEST_AS_COMMAND=1")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errs.String(), code
}

// examServer answers the admin routes the way the exam server does, and refuses every student's login: the class is made, and no student
// gets to work.
func examServer(t *testing.T, classStatus int) *httptest.Server {
	answers := map[string]struct {
		status int
		body   string
	}{
		"POST /admin/classes":                 {classStatus, `{"class":{"class_id":"c1"}}`},
		"POST /admin/class/c1/workspace-exam": {201, `{"exam_id":"e1"}`},
		"GET /admin/exams":                    {200, `{"current_exam_id":""}`},
		"POST /admin/exam/e1/publish":         {200, `{}`},
		"POST /login":                         {403, `{"error":"no"}`},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		answer, ok := answers[r.Method+" "+r.URL.Path]
		if !ok {
			answer.status, answer.body = 404, "no such route"
		}
		w.WriteHeader(answer.status)
		_, _ = io.WriteString(w, answer.body)
	}))
	t.Cleanup(server.Close)
	return server
}

// files makes a token file and a package folder.
func files(t *testing.T) (token, pkg string) {
	t.Helper()
	dir := t.TempDir()
	token, pkg = filepath.Join(dir, "token"), filepath.Join(dir, "pkg")
	if err := os.WriteFile(token, []byte("admin-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"document.json": `{"kind":"workspace"}`, "starter.tar": "S"} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return token, pkg
}

func TestTheCommandSaysWhatItLacks(t *testing.T) {
	token, pkg := files(t)
	for _, c := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{"no server", nil, "cbe-loadtest: -server is required\n"},
		{"a token file that is not there", []string{"-server", "http://x", "-admin-token-file", filepath.Join(pkg, "none"), "-package", pkg},
			"cbe-loadtest: -admin-token-file needs a readable file and -package\n"},
		{"a token file and no package", []string{"-server", "http://x", "-admin-token-file", token},
			"cbe-loadtest: -admin-token-file needs a readable file and -package\n"},
		{"no PIN for an exam that is there", []string{"-server", "http://x"}, "cbe-loadtest: -pin is required for an exam that is already there\n"},
		{"a storm that is not a time", []string{"-server", "http://x", "-pin", "1234", "-storms", "1m, soon"},
			"cbe-loadtest: -storms: time: invalid duration \"soon\"\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, code := command(t, c.args...)
			if code != 2 || stderr != c.stderr || stdout != "" {
				t.Errorf("exit %d, stderr %q, stdout %q; want 2 and %q", code, stderr, stdout, c.stderr)
			}
		})
	}
}

func TestTheCommandSaysWhyTheClassWasNotMade(t *testing.T) {
	server := examServer(t, 400)
	token, pkg := files(t)
	stdout, stderr, code := command(t, "-server", server.URL, "-admin-token-file", token, "-package", pkg)
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "cbe-loadtest: making the class: POST /admin/classes?name=Load+test+") ||
		!strings.HasSuffix(stderr, " = 400: {\"class\":{\"class_id\":\"c1\"}}\n") {
		t.Errorf("exit %d, stderr %q, stdout %q", code, stderr, stdout)
	}
}

// A whole run, with a class whose logins are all refused: the exam is made and published, the steady state comes and goes with no one in it,
// and the results are written and reported.
func TestTheCommandMakesTheExamRunsTheClassAndWritesTheResults(t *testing.T) {
	server := examServer(t, 201)
	token, pkg := files(t)
	out := filepath.Join(t.TempDir(), "results")
	stdout, stderr, code := command(t, "-server", server.URL, "-admin-token-file", token, "-package", pkg, "-pin", "SECRET",
		"-students", "2", "-ramp", "10ms", "-duration", "300ms", "-out", out)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q, stdout %q", code, stderr, stdout)
	}
	for _, want := range []string{
		"the class and the exam e1 are made; the PIN is SECRET\n",
		" 2 students are logging in over 10ms\n",
		` LT001: /login: 403 {"error":"no"}` + "\n",
		` LT002: /login: 403 {"error":"no"}` + "\n",
		" 0 of 2 students are working; the steady state starts\n",
		" storm 1: every student builds the whole project now\n",
		" the steady state is over after 0s: the students submit\n",
		"\n0 of 2 students worked for 0s. The results are in " + out + ".\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the output has no %q:\n%s", want, stdout)
		}
	}
	data, err := os.ReadFile(filepath.Join(out, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var summary map[string]any
	if err := json.Unmarshal(data, &summary); err != nil || summary["students"] != float64(2) || summary["ready"] != float64(0) {
		t.Errorf("summary.json: %s (%v)", data, err)
	}
	machine, err := os.ReadFile(filepath.Join(out, "machine.csv"))
	if err != nil || !strings.HasPrefix(string(machine), "seconds_from_steady_state") {
		t.Errorf("machine.csv: %q (%v)", machine, err)
	}
}

func TestTheCommandMakesUpAPINAndSaysWhenTheResultsCannotBeWritten(t *testing.T) {
	server := examServer(t, 201)
	token, pkg := files(t)
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := command(t, "-server", server.URL, "-admin-token-file", token, "-package", pkg,
		"-students", "1", "-ramp", "10ms", "-duration", "100ms", "-storms", "50ms", "-out", filepath.Join(blocked, "results"))
	if code != 1 || !strings.HasPrefix(stderr, "cbe-loadtest: ") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "the class and the exam e1 are made; the PIN is load-") {
		t.Errorf("the output has no PIN made up:\n%s", stdout)
	}
}

// The students are given the server's address without the / it may end with (the exam is made with the address as it is given).
func TestTheStudentsOfAnExamThatIsThereUseTheAddressWithoutItsSlash(t *testing.T) {
	server := examServer(t, 201)
	stdout, stderr, code := command(t, "-server", server.URL+"/", "-pin", "1234", "-students", "1", "-ramp", "10ms", "-duration", "100ms",
		"-out", filepath.Join(t.TempDir(), "results"))
	if code != 0 || stderr != "" || !strings.Contains(stdout, ` LT001: /login: 403 {"error":"no"}`+"\n") || strings.Contains(stdout, "are made") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
}
