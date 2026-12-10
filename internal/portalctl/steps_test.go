package portalctl

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"exam-platform/internal/portalctl/sys"
)

// stepCtx is a machine the installer has been run on, for one step at a time.
func stepCtx(t *testing.T, config string) (*sys.Fake, *Ctx) {
	t.Helper()
	f := machine()
	return f, NewCtx(f, values(t, config), &bytes.Buffer{})
}

// checked is what a step's Check says, when it says no error.
func checked(t *testing.T, c *Ctx, s Step) (bool, string) {
	t.Helper()
	done, why, err := s.Check(c)
	if err != nil {
		t.Fatalf("%s: %v", s.Name, err)
	}
	return done, why
}

// A system unit is written, then linked, then enabled; each check says the first of them that is not done.
func TestASystemUnitIsCheckedWrittenLinkedAndEnabled(t *testing.T) {
	f, c := stepCtx(t, "")
	unit, file := "cbe-server.service", "/opt/cbe-portal/lib/systemd/cbe-server.service"
	want, err := c.L.Unit(unit)
	if err != nil {
		t.Fatal(err)
	}
	s := systemUnitStep(unit, true)
	if done, why := checked(t, c, s); done || why != "write "+file {
		t.Errorf("nothing there: %v %q", done, why)
	}
	f.Install(file, want, 0o644)
	if done, why := checked(t, c, s); done || why != "link it into /etc/systemd/system" {
		t.Errorf("written: %v %q", done, why)
	}
	if err := f.Symlink(file, "/etc/systemd/system/"+unit); err != nil {
		t.Fatal(err)
	}
	if done, why := checked(t, c, s); done || why != "enable it at boot" {
		t.Errorf("linked: %v %q", done, why)
	}
	if done, why := checked(t, c, systemUnitStep(unit, false)); !done || why != "" {
		t.Errorf("linked, and not to be enabled: %v %q", done, why)
	}
	_, _ = f.Run("systemctl", "enable", unit)
	if done, why := checked(t, c, s); !done || why != "" {
		t.Errorf("enabled: %v %q", done, why)
	}
}

// Applying a system unit writes it, links it, reloads systemd and enables it; a unit that was there and is now another is marked to be
// restarted, and a new one is not.
func TestASystemUnitIsAppliedAndAChangedOneIsToBeRestarted(t *testing.T) {
	f, c := stepCtx(t, "")
	unit, file := "cbe-server.service", "/opt/cbe-portal/lib/systemd/cbe-server.service"
	if err := systemUnitStep(unit, true).Apply(c); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.Calls, "\n"); got != "systemctl link "+file+"\nsystemctl daemon-reload\nsystemctl enable "+unit {
		t.Errorf("calls:\n%s", got)
	}
	if c.Changed["restart:"+unit] {
		t.Error("a new unit is marked to be restarted")
	}
	if done, why := checked(t, c, systemUnitStep(unit, true)); !done {
		t.Errorf("after it was applied: %q", why)
	}
	f.Calls = nil
	f.Install(file, "[Unit]\nDescription=old\n", 0o644)
	if err := systemUnitStep(unit, false).Apply(c); err != nil {
		t.Fatal(err)
	}
	if want, _ := c.L.Unit(unit); f.Text(file) != want || !c.Changed["restart:"+unit] {
		t.Errorf("a changed unit: written %v, restart %v", f.Text(file) == want, c.Changed["restart:"+unit])
	}
	if got := strings.Join(f.Calls, "\n"); got != "systemctl link "+file+"\nsystemctl daemon-reload" {
		t.Errorf("a unit that is not to be enabled:\n%s", got)
	}
}

// What stops a system unit is said, and nothing after it is done.
func TestASystemUnitStopsAtWhatFails(t *testing.T) {
	_, c := stepCtx(t, "")
	if _, _, err := systemUnitStep("nope.service", false).Check(c); err == nil {
		t.Error("Check: a unit with no template")
	}
	if err := systemUnitStep("nope.service", false).Apply(c); err == nil {
		t.Error("Apply: a unit with no template")
	}
	for _, prefix := range []string{"systemctl link", "systemctl daemon-reload", "systemctl enable"} {
		f, c := stepCtx(t, "")
		f.Failures[prefix] = errors.New(prefix + " failed")
		if err := systemUnitStep("cbe-server.service", true).Apply(c); err == nil || err.Error() != prefix+" failed" {
			t.Errorf("%s: %v", prefix, err)
		}
		if last := f.Calls[len(f.Calls)-1]; !strings.HasPrefix(last, prefix) {
			t.Errorf("%s: it went on to %s", prefix, last)
		}
	}
	f, c := stepCtx(t, "")
	f.Install("/opt/cbe-portal/lib/systemd", "a file", 0o644)
	if err := systemUnitStep("cbe-server.service", true).Apply(c); err == nil || len(f.Calls) != 0 {
		t.Errorf("a file where the units go: %v, %v", err, f.Calls)
	}
}

// A user unit is for the runner's account: nothing is done before it is made; then it is written, linked into the runner's user units, and
// enabled in the runner's user manager.
func TestAUserUnitIsCheckedWrittenLinkedAndEnabled(t *testing.T) {
	f, c := stepCtx(t, workspaceConfig)
	unit, file := "cbe-runner.service", "/opt/cbe-portal/lib/systemd/cbe-runner.service"
	s := userUnitStep(unit, true)
	if done, why := checked(t, c, s); done || why != "the account is not made yet" {
		t.Errorf("no account: %v %q", done, why)
	}
	f.AddUser("cbe-runner", 1001, "/home/cbe-runner")
	if done, why := checked(t, c, s); done || why != "write "+file {
		t.Errorf("nothing there: %v %q", done, why)
	}
	want, err := c.L.Unit(unit)
	if err != nil {
		t.Fatal(err)
	}
	f.Install(file, want, 0o644)
	if done, why := checked(t, c, s); done || why != "link it into the runner's user units" {
		t.Errorf("written: %v %q", done, why)
	}
	dir := "/home/cbe-runner/.config/systemd/user"
	_ = f.MkdirAll(dir, 0o755)
	if err := f.Symlink(file, dir+"/"+unit); err != nil {
		t.Fatal(err)
	}
	if done, why := checked(t, c, s); done || why != "enable it" {
		t.Errorf("linked: %v %q", done, why)
	}
	if done, why := checked(t, c, userUnitStep(unit, false)); !done || why != "" {
		t.Errorf("linked, and not to be enabled: %v %q", done, why)
	}
	_, _ = f.RunAs("cbe-runner", nil, "systemctl", "--user", "enable", unit)
	if done, why := checked(t, c, s); !done || why != "" {
		t.Errorf("enabled: %v %q", done, why)
	}
	if _, _, err := userUnitStep("nope.service", false).Check(c); err == nil {
		t.Error("a unit with no template")
	}
}

// Applying a user unit makes the runner's folders for it (the runner's, when this run makes them), links it as the runner's, and speaks to
// the runner's user manager; what was where the link goes is kept aside.
func TestAUserUnitIsAppliedAsTheRunners(t *testing.T) {
	f, c := stepCtx(t, workspaceConfig)
	f.AddUser("cbe-runner", 1001, "/home/cbe-runner")
	unit, file := "cbe-runner.service", "/opt/cbe-portal/lib/systemd/cbe-runner.service"
	_ = f.MkdirAll("/home/cbe-runner/.config", 0o700) // there already, and root's: it is not given away
	link := "/home/cbe-runner/.config/systemd/user/" + unit
	if err := userUnitStep(unit, true).Apply(c); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.Calls, "\n"); got != "[cbe-runner] systemctl --user daemon-reload\n[cbe-runner] systemctl --user enable "+unit {
		t.Errorf("calls:\n%s", got)
	}
	if f.Stat("/home/cbe-runner/.config").UID != 0 {
		t.Error("a folder that was there was given to the runner")
	}
	for _, folder := range []string{"/home/cbe-runner/.config/systemd", "/home/cbe-runner/.config/systemd/user"} {
		if info := f.Stat(folder); info.UID != 1001 || info.GID != 1001 {
			t.Errorf("%s was made and not given to the runner: %+v", folder, info)
		}
	}
	if info := f.Stat(link); !info.IsLink || info.Target != file || info.UID != 1001 {
		t.Errorf("the link: %+v", info)
	}
	if c.Changed["restart:"+unit] {
		t.Error("a new unit is marked to be restarted")
	}
	if done, why := checked(t, c, userUnitStep(unit, true)); !done {
		t.Errorf("after it was applied: %q", why)
	}
	// Again, with a file where the link goes and a changed unit: the file is kept aside, and the unit is to be restarted.
	f.Calls = nil
	_ = f.Remove(link)
	f.Install(link, "[Unit]\nDescription=mine\n", 0o644)
	f.Install(file, "[Unit]\nDescription=old\n", 0o644)
	if err := userUnitStep(unit, false).Apply(c); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.Calls, "\n"); got != "[cbe-runner] systemctl --user daemon-reload" || !c.Changed["restart:"+unit] {
		t.Errorf("a changed unit: restart %v, calls:\n%s", c.Changed["restart:"+unit], got)
	}
	if f.Text(link+".before-cbe-portalctl") != "[Unit]\nDescription=mine\n" {
		t.Error("what was where the link goes was not kept")
	}
	if info := f.Stat(link); !info.IsLink || info.Target != file || info.UID != 1001 {
		t.Errorf("the link again: %+v", info)
	}
}

// What stops a user unit is said, and nothing after it is done.
func TestAUserUnitStopsAtWhatFails(t *testing.T) {
	_, c := stepCtx(t, workspaceConfig)
	if err := userUnitStep("nope.service", false).Apply(c); err == nil {
		t.Error("a unit with no template")
	}
	for _, prefix := range []string{"systemctl --user daemon-reload", "systemctl --user enable"} {
		f, c := stepCtx(t, workspaceConfig)
		f.AddUser("cbe-runner", 1001, "/home/cbe-runner")
		f.Failures[prefix] = errors.New(prefix + " failed")
		if err := userUnitStep("cbe-runner.service", true).Apply(c); err == nil || err.Error() != prefix+" failed" {
			t.Errorf("%s: %v", prefix, err)
		}
		if last := f.Calls[len(f.Calls)-1]; !strings.HasPrefix(last, "[cbe-runner] "+prefix) {
			t.Errorf("%s: it went on to %s", prefix, last)
		}
	}
	f, c := stepCtx(t, workspaceConfig)
	f.AddUser("cbe-runner", 1001, "/home/cbe-runner")
	f.Install("/home/cbe-runner/.config", "a file", 0o644)
	if err := userUnitStep("cbe-runner.service", true).Apply(c); err == nil || len(f.Calls) != 0 {
		t.Errorf("a file where a folder goes: %v, %v", err, f.Calls)
	}
	g, c := stepCtx(t, workspaceConfig)
	g.AddUser("cbe-runner", 1001, "/home/cbe-runner")
	g.Install("/opt/cbe-portal/lib/systemd", "a file", 0o644)
	if err := userUnitStep("cbe-runner.service", true).Apply(c); err == nil || len(g.Calls) != 0 {
		t.Errorf("a file where the units go: %v, %v", err, g.Calls)
	}
}

// The runner's settings cannot be written before its account is made, nor where a file is in the way.
func TestTheRunnersSettingsStopAtWhatFails(t *testing.T) {
	_, c := stepCtx(t, workspaceConfig)
	if err := runnerConfigStep().Apply(c); err == nil || err.Error() != "the account cbe-runner is not made yet" {
		t.Errorf("no account: %v", err)
	}
	f, c := stepCtx(t, workspaceConfig)
	f.AddUser("cbe-runner", 1001, "/home/cbe-runner")
	f.Install("/opt/cbe-portal/etc", "a file", 0o644)
	if err := runnerConfigStep().Apply(c); err == nil {
		t.Error("a file where the settings' folder goes")
	}
}

// The accounts are removed runner first; a removal that fails stops the step there.
func TestTheAccountsStopAtTheRemovalThatFails(t *testing.T) {
	for _, test := range []struct{ prefix, left string }{
		{"userdel --remove cbe-runner", "remove cbe-server, cbe-runner, group cbe-ipc"},
		{"userdel cbe-server", "remove cbe-server, group cbe-ipc"},
		{"groupdel", "remove group cbe-ipc"},
	} {
		f, c := stepCtx(t, workspaceConfig)
		f.AddUser("cbe-server", 990, "/var/lib/cbe-server")
		f.AddUser("cbe-runner", 1001, "/home/cbe-runner")
		if _, err := f.Run("groupadd", "cbe-ipc"); err != nil {
			t.Fatal(err)
		}
		f.Failures[test.prefix] = errors.New(test.prefix + " failed")
		if err := accountsStep().Apply(c); err == nil || err.Error() != test.prefix+" failed" {
			t.Errorf("%s: %v", test.prefix, err)
		}
		if done, why := checked(t, c, accountsStep()); done || why != test.left {
			t.Errorf("%s: what is left is %q", test.prefix, why)
		}
	}
}

// blkidSays is a machine whose blkid finds a file system the fake cannot make.
type blkidSays struct {
	*sys.Fake
	fstype string
}

func (b blkidSays) Run(name string, args ...string) (string, error) {
	if name == "blkid" && len(args) > 1 && args[len(args)-2] == "TYPE" {
		return b.fstype + "\n", nil
	}
	return b.Fake.Run(name, args...)
}

// A new volume file is made empty, without copy-on-write on btrfs, then sized, kept to root, formatted, and put in fstab as a loop
// device mounted after its folder.
func TestAVolumeFileIsMadeFormattedAndSaidInFstab(t *testing.T) {
	f, c := stepCtx(t, workspaceConfig)
	file := "/data/cbe-platform/cbe-portal-work.img"
	source, line, err := prepareVolume(c)
	if err != nil {
		t.Fatal(err)
	}
	if source != file || line != file+" /data/cbe-platform/work xfs loop,prjquota,nofail,x-systemd.requires-mounts-for=/data/cbe-platform 0 0" {
		t.Errorf("source %q, line %q", source, line)
	}
	want := "touch " + file + "\nstat -f -c %T /data/cbe-platform\ntruncate -s 32G " + file + "\nblkid -o value -s TYPE " + file + "\nmkfs.xfs -q -L cbework " + file
	if got := strings.Join(f.Calls, "\n"); got != want {
		t.Errorf("calls:\n%s\nwant:\n%s", got, want)
	}
	if info := f.Stat(file); info.Mode != 0o600 || info.Size != 32<<30 {
		t.Errorf("the file: %+v", info)
	}
	// An XFS file that is there is used as it is, and kept to root.
	_ = f.Chmod(file, 0o644)
	f.Calls = nil
	if _, _, err := prepareVolume(c); err != nil || strings.Join(f.Calls, "\n") != "blkid -o value -s TYPE "+file || f.Stat(file).Mode != 0o600 {
		t.Errorf("an XFS file: %v, %v, %v", err, f.Calls, f.Stat(file).Mode)
	}
}

// What is not made, or not formatted, is said; nothing after it is done.
func TestAVolumeFileStopsAtWhatFails(t *testing.T) {
	file := "/data/cbe-platform/cbe-portal-work.img"
	for _, test := range []struct {
		name  string
		setup func(f *sys.Fake, c *Ctx)
		want  string
	}{
		{"not a size", func(f *sys.Fake, c *Ctx) { c.L.VolumeSize = "G" }, `"G" is not a size`},
		{"little room", func(f *sys.Fake, c *Ctx) { f.Free["/data/cbe-platform"] = 1 << 30 }, "/data/cbe-platform has only 1024 MiB free: the volume file grows as students use it, and needs room"},
		{"a file where the folder goes", func(f *sys.Fake, c *Ctx) { f.Install("/data/cbe-platform", "a file", 0o644) }, "/data/cbe-platform is not a folder"},
		{"touch", func(f *sys.Fake, c *Ctx) { f.Failures["touch"] = errors.New("touch failed") }, "touch failed"},
		{"btrfs", func(f *sys.Fake, c *Ctx) { f.FS["/data"] = "btrfs"; f.Failures["chattr"] = errors.New("chattr failed") },
			"the folder is on btrfs and " + file + " cannot be made without copy-on-write: chattr failed"},
		{"truncate", func(f *sys.Fake, c *Ctx) { f.Failures["truncate"] = errors.New("truncate failed") }, "truncate failed"},
		{"mkfs", func(f *sys.Fake, c *Ctx) { f.Failures["mkfs.xfs"] = errors.New("mkfs failed") }, "mkfs failed"},
		{"a file that was there", func(f *sys.Fake, c *Ctx) { f.Install(file, "", 0o600) },
			file + " has no file system and was not made by this run, so it is not formatted"},
		{"another file system", func(f *sys.Fake, c *Ctx) { c.Sys = blkidSays{f, "ext4"} }, file + " is a ext4 file system, not XFS, and is not formatted over"},
	} {
		f, c := stepCtx(t, workspaceConfig)
		test.setup(f, c)
		if _, _, err := prepareVolume(c); err == nil || err.Error() != test.want {
			t.Errorf("%s: %v, want %q", test.name, err, test.want)
		}
		if test.name != "mkfs" && strings.Contains(strings.Join(f.Calls, "\n"), "mkfs") {
			t.Errorf("%s: it was formatted", test.name)
		}
	}
}

// A device that is not XFS is formatted; one that is, is not; it is in fstab by its UUID.
func TestADeviceIsPreparedByItsUUID(t *testing.T) {
	config := "WORKSPACE_ENABLED=yes\nDATA_DIR=/data/cbe-platform\nCREATE_XFS_VOLUME=yes\nXFS_DEVICE=/dev/sdb1\nXFS_DEVICE_ERASE=yes\n"
	f, c := stepCtx(t, config)
	f.Install("/dev/sdb1", "", 0o660)
	source, line, err := prepareVolume(c)
	if err != nil || source != "/dev/sdb1" || line != "UUID=uuid-of-sdb1 /data/cbe-platform/work xfs prjquota,nofail 0 0" {
		t.Errorf("%q, %q, %v", source, line, err)
	}
	f.Calls = nil
	if _, _, err := prepareVolume(c); err != nil || strings.Contains(strings.Join(f.Calls, "\n"), "mkfs") {
		t.Errorf("an XFS device was formatted again: %v, %v", err, f.Calls)
	}
	g, c := stepCtx(t, config)
	g.Install("/dev/sdb1", "", 0o660)
	g.Failures["mkfs.xfs"] = errors.New("mkfs failed")
	if _, _, err := prepareVolume(c); err == nil || err.Error() != "mkfs failed" {
		t.Errorf("mkfs: %v", err)
	}
	h, c := stepCtx(t, config)
	h.Install("/dev/sdb1", "", 0o660)
	h.Failures["blkid -o value -s UUID"] = errors.New("blkid failed")
	if _, _, err := prepareVolume(c); err == nil || err.Error() != "the UUID of /dev/sdb1 cannot be read: blkid failed" {
		t.Errorf("no UUID: %v", err)
	}
}
