//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The tests that need the command's own standard input (shell) run it as a program: the test binary is started again with this variable
// set, and runs main instead of the tests.
func TestMain(m *testing.M) {
	if os.Getenv("CBE_AGENT_CLI_AS_COMMAND") == "1" {
		main()
	}
	os.Exit(m.Run())
}

// command runs cbe-agent-cli as a program, with this standard input.
func command(t *testing.T, stdin *os.File, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "CBE_AGENT_CLI_AS_COMMAND=1")
	cmd.Stdin = stdin
	cmd.Stdout, cmd.Stderr = &bytes.Buffer{}, &bytes.Buffer{}
	return cmd
}

// exitCode is how a program that ran ended.
func exitCode(t *testing.T, err error) int {
	t.Helper()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("standard input is gone") }

func TestCommandsSayWhatWentWrong(t *testing.T) {
	socket, work := startAgent(t)
	for _, step := range []struct {
		args   []string
		stdin  string
		code   int
		stdout string // a substring
		stderr string // a substring
	}{
		{[]string{"-nonsense"}, "", 2, "", "flag provided but not defined: -nonsense"},
		{[]string{"write"}, "", 2, "", "write takes 1 argument(s)"},
		{[]string{"create"}, "", 2, "", "create takes 1 argument(s)"},
		{[]string{"mkdir"}, "", 2, "", "mkdir takes 1 argument(s)"},
		{[]string{"attach"}, "", 2, "", "attach takes 1 argument(s)"},
		{[]string{"raw"}, "", 2, "", "raw takes 1 argument(s)"},
		{[]string{"shell", "-nonsense"}, "", 2, "", "flag provided but not defined: -nonsense"},
		{[]string{"write", "none.txt"}, "x", 1, "", "NOT_FOUND"},
		{[]string{"create", "made.txt"}, "made\n", 0, "sha256:", ""},
		{[]string{"-json", "cat", "made.txt"}, "", 0, `"content":"made\n"`, ""},
		{[]string{"-json", "write", "made.txt"}, "again\n", 0, `"version":"sha256:`, ""},
		{[]string{"mkdir", "made.txt"}, "", 1, "", "EXISTS"},
		{[]string{"mv", "none.txt", "other.txt"}, "", 1, "", "NOT_FOUND"},
	} {
		code, stdout, stderr := cli(t, socket, step.stdin, step.args...)
		if code != step.code || !strings.Contains(stdout, step.stdout) || !strings.Contains(stderr, step.stderr) {
			t.Errorf("%v: code %d, stdout %q, stderr %q", step.args, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"write", "made.txt"}, {"create", "more.txt"}} {
		var out, errOut bytes.Buffer
		if code := run(append([]string{"-socket", socket}, args...), failingReader{}, &out, &errOut); code != 1 || errOut.String() != "standard input is gone\n" {
			t.Errorf("%v with a standard input that fails: %d, %q", args, code, errOut.String())
		}
	}
	if os.Geteuid() != 0 { // root writes where it likes
		locked := filepath.Join(work, "locked")
		if code, _, stderr := cli(t, socket, "x", "mkdir", "locked"); code != 0 {
			t.Fatal(stderr)
		}
		if code, _, stderr := cli(t, socket, "x", "create", "locked/a.txt"); code != 0 {
			t.Fatal(stderr)
		}
		if err := os.Chmod(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
		if code, _, stderr := cli(t, socket, "y", "write", "locked/a.txt"); code != 1 || stderr == "" {
			t.Errorf("a write the agent cannot do: %d, %q", code, stderr)
		}
	}
}

// open opens a terminal with raw, and returns its number.
func open(t *testing.T, socket, cmd string) uint32 {
	t.Helper()
	request, _ := json.Marshal(map[string]any{"type": "pty.open", "cols": 100, "rows": 30, "cmd": cmd})
	code, stdout, stderr := cli(t, socket, "", "raw", string(request))
	var reply struct {
		Term uint32 `json:"term"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &reply) != nil || reply.Term == 0 {
		t.Fatalf("opening %q: %d, %q, %q", cmd, code, stdout, stderr)
	}
	return reply.Term
}

func TestTerminalsAreListedAttachedAndClosed(t *testing.T) {
	socket, _ := startAgent(t)
	running := open(t, socket, "sleep 30")
	ended := open(t, socket, "exit 3")
	want := fmt.Sprintf("%d  100x30  running  sleep 30\n%d  100x30  exited 3  exit 3\n", running, ended)
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, stdout, _ := cli(t, socket, "", "terms")
		if code == 0 && stdout == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("terms = %d, %q; want %q", code, stdout, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, stdout, _ := cli(t, socket, "", "-json", "terms"); code != 0 || !strings.Contains(stdout, `"terminals":[`) {
		t.Errorf("-json terms = %d, %q", code, stdout)
	}
	if code, _, stderr := cli(t, socket, "", "close", fmt.Sprint(running)); code != 0 {
		t.Errorf("close = %d, %q", code, stderr)
	}
	later := open(t, socket, "sleep 0.5; echo attached; exit 7")
	if code, stdout, _ := cli(t, socket, "", "attach", fmt.Sprint(later)); code != 7 || !strings.Contains(stdout, "attached") {
		t.Errorf("attach = %d, %q", code, stdout)
	}
	if code, _, stderr := cli(t, socket, "", "attach", "99"); code != 1 || !strings.Contains(stderr, "NOT_FOUND") {
		t.Errorf("attach to no terminal = %d, %q", code, stderr)
	}
}

func TestAStreamEndsWhenTheAgentGoes(t *testing.T) {
	socket, _, stop := startStoppableAgent(t)
	go func() {
		time.Sleep(300 * time.Millisecond)
		stop()
	}()
	if code, _, _ := cli(t, socket, "", "exec", "sleep", "30"); code != 1 {
		t.Errorf("exec while the agent stops = %d, want 1", code)
	}
}

// openPTY opens a pseudo-terminal: the side a terminal emulator holds, and the terminal a program is given.
func openPTY(t *testing.T) (master, tty *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close() })
	return master, tty
}

func resize(t *testing.T, tty *os.File, rows, cols uint16) {
	t.Helper()
	if err := unix.IoctlSetWinsize(int(tty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: rows, Col: cols}); err != nil {
		t.Fatal(err)
	}
}

func echoes(t *testing.T, tty *os.File) bool {
	t.Helper()
	termios, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return termios.Lflag&unix.ECHO != 0
}

// The shell is a terminal of the agent on the real terminal: it puts the terminal in raw mode, sends what is typed, follows the terminal's
// size, exits with the shell's code and gives the terminal back as it was.
func TestShellIsAnInteractiveTerminalOfTheAgent(t *testing.T) {
	socket, _ := startAgent(t)
	master, tty := openPTY(t)
	resize(t, tty, 30, 100)
	cmd := command(t, tty, "-socket", socket, "shell")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The shell has the terminal once it no longer echoes; it follows the size a moment after that.
	for deadline := time.Now().Add(10 * time.Second); echoes(t, tty); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the shell did not take the terminal")
		}
	}
	time.Sleep(100 * time.Millisecond)
	resize(t, tty, 40, 120)
	if err := cmd.Process.Signal(syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	if _, err := master.WriteString("sleep 0.5; stty size; exit 5\n"); err != nil {
		t.Fatal(err)
	}
	code := exitCode(t, cmd.Wait())
	stdout := cmd.Stdout.(*bytes.Buffer).String()
	if code != 5 || !strings.Contains(stdout, "40 120") {
		t.Errorf("shell = %d, stdout %q, stderr %q", code, stdout, cmd.Stderr.(*bytes.Buffer).String())
	}
	if !echoes(t, tty) {
		t.Error("the terminal was not given back as it was")
	}
}

func TestShellNeedsATerminalAndAFolderThatIsThere(t *testing.T) {
	socket, _ := startAgent(t)
	notATerminal, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer notATerminal.Close()
	cmd := command(t, notATerminal, "-socket", socket, "shell")
	if code := exitCode(t, cmd.Run()); code != 2 || cmd.Stderr.(*bytes.Buffer).String() != "shell needs a terminal on standard input\n" {
		t.Errorf("shell without a terminal = %d, %q", code, cmd.Stderr.(*bytes.Buffer).String())
	}
	_, tty := openPTY(t)
	resize(t, tty, 24, 80)
	cmd = command(t, tty, "-socket", socket, "shell", "-cwd", "missing")
	if code := exitCode(t, cmd.Run()); code != 1 || !strings.Contains(cmd.Stderr.(*bytes.Buffer).String(), "NOT_FOUND") {
		t.Errorf("shell in a folder that is not there = %d, %q", code, cmd.Stderr.(*bytes.Buffer).String())
	}
	if !echoes(t, tty) {
		t.Error("a shell that did not start changed the terminal")
	}
}
