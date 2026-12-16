package portalctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"exam-platform/internal/imagecheck"
	"exam-platform/internal/portalctl/sys"
)

// withConfig is a machine with a configuration file in /root/cbe.conf.
func withConfig(config string) *sys.Fake {
	f := machine()
	f.Install("/root/cbe.conf", config, 0o644)
	return f
}

// Each reason configure stops for is said, on the error output, with the exit status of its kind: 2 for what was asked, 1 for the machine.
func TestConfigureSaysWhyItStops(t *testing.T) {
	full := withConfig(workspaceConfig)
	full.Install("/data/cbe-platform/cbe-portal-work.img", "something", 0o600)
	failing := withConfig("")
	failing.Failures["useradd"] = errors.New("useradd: cannot lock /etc/passwd")
	for _, test := range []struct {
		name        string
		f           *sys.Fake
		interactive bool
		args        []string
		code        int
		start, end  string
	}{
		{"--interactive without a terminal", withConfig(""), false, []string{"--config", "/root/cbe.conf", "--interactive"}, 2, "error: --interactive needs a terminal\n", ""},
		{"no answer to a question", machine(), true, nil, 2, "error: no answer to ", "\n"},
		{"a plan that cannot be done", full, false, []string{"--config", "/root/cbe.conf", "--yes"}, 1, "", "\nerror: it cannot be done as it is: see the problems above\n"},
		{"no yes", withConfig(""), false, []string{"--config", "/root/cbe.conf"}, 1, "\nerror: changing the machine needs a yes: add --yes (or run this at a terminal)\n", ""},
		{"a step that fails", failing, false, []string{"--config", "/root/cbe.conf", "--yes"}, 1, "\nerror: ",
			"useradd: cannot lock /etc/passwd\nWhat was done stays done: put right the cause and run this again, and it goes on from there.\n"},
	} {
		code, s := command(test.f, "", test.interactive, append([]string{"configure"}, test.args...)...)
		errs := s.err.String()
		if code != test.code || !strings.HasPrefix(errs, test.start) || !strings.HasSuffix(errs, test.end) || test.end == "" && errs != test.start {
			t.Errorf("%s: exit %d\n%s", test.name, code, errs)
		}
	}
}

// A service that failed is said with systemd's own word, and a volume that is not mounted is not ready; either is an exit status of 1.
func TestStatusSaysWhatIsNotRunning(t *testing.T) {
	f := withConfig(workspaceConfig)
	if code, s := command(f, "", false, "configure", "--config", "/root/cbe.conf", "--yes"); code != 0 {
		t.Fatalf("%s\n%s", s.out.String(), s.err.String())
	}
	if _, err := f.Run("umount", "/data/cbe-platform/work"); err != nil {
		t.Fatal(err)
	}
	machine := saying{f, map[string]answer{"systemctl is-active cbe-server.service": {"failed\n", errors.New("exit status 3")}}}
	code, s := command(machine, "", false, "status")
	for _, want := range []string{
		"  cbe-server.service                           failed, at boot\n",
		"  students' volume                             NOT READY: /data/cbe-platform/work is not a mount point\n",
		"  student workspaces running                   0\n",
	} {
		if !strings.Contains(s.out.String(), want) {
			t.Errorf("the status lacks %q:\n%s", want, s.out.String())
		}
	}
	if code != 1 || s.err.Len() != 0 {
		t.Errorf("exit %d: %s", code, s.err.String())
	}
}

// run is the command with a container runtime of the test's own.
func (c *classImage) runWith(podman imagecheck.Podman, args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	code := Main(args, Env{Sys: c.f, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Exe: "/opt/cbe-portal/bin/cbe-portalctl", Version: "test", Podman: podman})
	return code, out.String(), errs.String()
}

// What image install and image list need, and what they say when it is not there.
func TestImageInstallAndListSayWhatTheyLack(t *testing.T) {
	c := newClassImage(t, pythonFile)
	_ = c.f.Remove("/opt/cbe-portal/etc/runner.json")
	const noSettings = "error: the runner's settings are not there (/opt/cbe-portal/etc/runner.json): run cbe-portalctl configure first\n"
	if code, _, errs := c.install("nn-2026", c.dir); code != 1 || errs != noSettings {
		t.Errorf("install without the runner's settings: exit %d\n%s", code, errs)
	}
	if code, _, errs := c.run("image", "list"); code != 1 || errs != noSettings {
		t.Errorf("list without the runner's settings: exit %d\n%s", code, errs)
	}

	// The runner's account is gone, and no runtime is given: the runner's own cannot be reached.
	c = newClassImage(t, pythonFile)
	_, _ = c.f.Run("pkill", "-KILL", "-u", "cbe-runner")
	if _, err := c.f.Run("userdel", "--remove", "cbe-runner"); err != nil {
		t.Fatal(err)
	}
	const noRunner = "error: the account cbe-runner does not exist: this server has not been configured for workspace exams\n"
	if code, _, errs := c.runWith(nil, "image", "install", "nn-2026", c.dir, "--agent", c.agent); code != 1 || errs != noRunner {
		t.Errorf("install without the runner's account: exit %d\n%s", code, errs)
	}
	if code, _, errs := c.runWith(nil, "image", "list"); code != 1 || errs != noRunner {
		t.Errorf("list without the runner's account: exit %d\n%s", code, errs)
	}

	// A course's checks with a mistake are said before the build.
	c = newClassImage(t, pythonFile)
	if err := os.WriteFile(filepath.Join(c.dir, "image", "checks"), []byte("# check:\ntrue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := c.install("nn-2026", c.dir, "--test", "--restart"); code != 1 || !strings.HasPrefix(errs, "error: ") || !strings.Contains(errs, "`# check:` is followed by what the check checks") || len(c.runtime.calls) != 0 {
		t.Errorf("a mistake in the checks: exit %d\n%s\n%v", code, errs, c.runtime.calls)
	}

	// A runtime that does not answer: nothing is approved.
	c = newClassImage(t, pythonFile)
	written := c.f.Text("/opt/cbe-portal/etc/runner.json")
	silent := func(context.Context, []string, io.Writer, io.Writer) error { return errors.New("no runtime") }
	if code, out, errs := c.runWith(silent, "image", "install", "nn-2026", c.dir, "--agent", c.agent); code != 1 || !strings.HasPrefix(errs, "error: ") || strings.Contains(out, "Installed") || c.f.Text("/opt/cbe-portal/etc/runner.json") != written {
		t.Errorf("a runtime that does not answer: exit %d\n%s\n%s", code, out, errs)
	}
}

// The runtime an image is installed with is the runner account's, and root writes the folders it builds from: they are given to that account. With a
// runtime of a test's own, which is the account the test runs as, there is nobody to give them to.
func TestImageInstallGivesTheFoldersOfTheBuildToTheRunnersAccount(t *testing.T) {
	c := newClassImage(t, pythonFile)
	u, ok := c.f.Lookup("cbe-runner")
	if !ok || u.UID == 0 {
		t.Fatalf("the runner's account: %+v", u)
	}
	env := Env{Sys: c.f, Stdout: io.Discard, Stderr: io.Discard, Exe: "/opt/cbe-portal/bin/cbe-portalctl"}
	in, err := newCourseInstall(env, "nn-2026", false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	options, _, err := in.options(c.dir, c.agent, false)
	if err != nil || options.Builder == nil || *options.Builder != (imagecheck.Account{UID: u.UID, GID: u.GID}) {
		t.Errorf("the builder: %+v, and the runner's account is %+v (%v)", options.Builder, u, err)
	}
	in.env.Podman = c.runtime.run
	if options, _, err := in.options(c.dir, c.agent, false); err != nil || options.Builder != nil {
		t.Errorf("with a runtime of the test's own: %+v (%v)", options.Builder, err)
	}
}

// Settings that approve no image say so in the list; settings with no list of images get one with the first install.
func TestImagesWhenTheRunnerApprovesNone(t *testing.T) {
	c := newClassImage(t, pythonFile)
	settings := c.settings(t)
	settings["images"] = map[string]any{}
	data, _ := json.Marshal(settings)
	c.f.Install("/opt/cbe-portal/etc/runner.json", string(data), 0o644)
	if code, out, errs := c.run("image", "list"); code != 0 || out != "The runner approves no course image: exams bring their own (`image install NAME DIR` installs one for a class).\n" || errs != "" {
		t.Errorf("no image: exit %d\n%s\n%s", code, out, errs)
	}
	delete(settings, "images")
	data, _ = json.Marshal(settings)
	c.f.Install("/opt/cbe-portal/etc/runner.json", string(data), 0o644)
	if code, out, errs := c.install("nn-2026", c.dir); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	if images, _ := c.settings(t)["images"].(map[string]any); len(images) != 1 || images["nn-2026"] != "localhost/cbe-course/nn-2026:latest" {
		t.Errorf("the approved images: %v", images)
	}
}
