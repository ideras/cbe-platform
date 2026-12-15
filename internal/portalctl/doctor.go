package portalctl

import (
	"fmt"
	"strconv"
	"strings"

	"exam-platform/internal/imagecheck"
)

// Level is how bad a finding of the pre-flight check is.
type Level int

const (
	OK Level = iota
	Warn
	Fail
)

// Finding is one thing the pre-flight check found out about the machine.
type Finding struct {
	Level Level
	Name  string
	Note  string
}

func (f Finding) String() string {
	label := map[Level]string{OK: "ok  ", Warn: "warn", Fail: "FAIL"}[f.Level]
	if f.Note == "" {
		return fmt.Sprintf("  %s  %s", label, f.Name)
	}
	return fmt.Sprintf("  %s  %s: %s", label, f.Name, f.Note)
}

// Doctor looks at the machine and says whether the configuration can be done on it and what is missing, changing nothing. A configuration
// is not started when a finding fails.
func Doctor(c *Ctx) []Finding {
	k := &checkup{c: c, l: c.L}
	k.system()
	if !k.l.Workspace {
		return k.out
	}
	k.agent()
	k.runtime()
	k.volume()
	if k.l.StorageDir != "" {
		if free, err := c.Sys.FreeBytes(k.l.StorageDir); err == nil && free < 10<<30 {
			k.add(Warn, "room for the images", fmt.Sprintf("%d GiB free where %s is: an image with Python's libraries is several GB", free>>30, k.l.StorageDir))
		}
	}
	return k.out
}

// checkup is what Doctor has found so far.
type checkup struct {
	c   *Ctx
	l   Layout
	out []Finding
}

func (k *checkup) add(level Level, name, note string) {
	k.out = append(k.out, Finding{level, name, note})
}

// system is what every server needs: systemd, the programs, the tools that make the accounts, and room for the data.
func (k *checkup) system() {
	c, l := k.c, k.l
	if _, found := c.Sys.LookPath("systemctl"); found && c.Sys.Stat("/run/systemd/system").IsDir {
		k.add(OK, "systemd", "")
	} else {
		k.add(Fail, "systemd", "this machine does not run systemd: the services are systemd units")
	}
	for _, name := range l.Programs() {
		if c.Sys.Stat(l.Bin(name)).Exists {
			k.add(OK, "program "+name, "")
		} else {
			k.add(Fail, "program "+name, l.Bin(name)+" is missing: the installer puts it there (reinstall), and WORKSPACE_ENABLED=no does not need the runner")
		}
	}
	for _, tool := range []string{"useradd", "groupadd", "usermod", "id"} {
		if _, found := c.Sys.LookPath(tool); !found {
			k.add(Fail, "program "+tool, "it is needed to make the accounts (package passwd or shadow-utils)")
		}
	}
	if free, err := c.Sys.FreeBytes(l.Data); err == nil {
		switch {
		case free < 1<<30:
			k.add(Fail, "room for the data", fmt.Sprintf("%s has %d MiB free", l.Data, free>>20))
		default:
			k.add(OK, "room for the data", fmt.Sprintf("%d GiB free where %s is", free>>30, l.Data))
		}
	}
}

// agent is the agent. The agent goes in every image the runner finishes and every image image install builds: it is looked at as they look
// at it (decision D-CB-9).
func (k *checkup) agent() {
	data, err := k.c.Sys.ReadFile(k.l.AgentBinary())
	if err != nil {
		return
	}
	if a, err := imagecheck.InspectAgent(data, k.c.Sys.Arch()); err != nil {
		k.add(Fail, "the agent", k.l.AgentBinary()+" cannot go in an image: "+err.Error()+" (reinstall the installer of this machine)")
	} else {
		k.add(OK, "the agent", fmt.Sprintf("static, linux/%s, sha256 %s", a.Arch, a.Sum[:12]))
	}
}

// runtime is what the containers need: podman, the uid maps, control groups v2 with their controllers, and lingering.
func (k *checkup) runtime() {
	c := k.c
	k.podman()
	for _, tool := range []string{"newuidmap", "newgidmap"} {
		if _, found := c.Sys.LookPath(tool); !found {
			k.add(Fail, "program "+tool, "rootless containers need it (package uidmap)")
		}
	}
	if data, err := c.Sys.ReadFile("/sys/fs/cgroup/cgroup.controllers"); err != nil {
		k.add(Fail, "control groups v2", "/sys/fs/cgroup/cgroup.controllers is not there: the containers' limits need cgroup v2 (the default on current systems)")
	} else {
		for _, need := range []string{"cpu", "memory", "pids"} {
			if !containsWord(string(data), need) {
				k.add(Fail, "control groups v2", "the "+need+" controller is not available")
			}
		}
	}
	if _, found := c.Sys.LookPath("loginctl"); !found {
		k.add(Fail, "program loginctl", "it is needed to let the runner's services outlive a login")
	}
}

// The releases of Podman this program is tried with (CI builds and installs an image with each): the oldest and the newest. doctor warns of one
// that is older or newer, and docs/deployment-linux.md names them.
var oldestTried, newestTried = release{4, 9}, release{5, 7}

// podman is the container runtime: there, not too old, and of a release this program was tried with. It says which podman it is (one put before the
// system's on PATH is what the image commands run, and not what the runner's service does), and its builder when the runner's runtime is there to say.
func (k *checkup) podman() {
	out, err := k.c.Sys.Run("podman", "--version")
	if err != nil {
		k.add(Fail, "podman", "it is not installed: the container runtime of the workspaces (apt install podman uidmap)")
		return
	}
	said, known := strings.TrimSpace(out), podmanRelease(out)
	if known != (release{}) && known.major < 4 {
		k.add(Fail, "podman", "version "+said+" is too old: 4 or later")
		return
	}
	if where, found := k.c.Sys.LookPath("podman"); found {
		said += " (" + where + ")"
	}
	if builder := k.builderVersion(); builder != "" {
		said += ", buildah " + builder
	}
	if known != (release{}) && (known.before(oldestTried) || newestTried.before(known)) {
		k.add(Warn, "podman", fmt.Sprintf("%s: this release of cbe-portalctl was tried with Podman %s to %s; try an image with image install --test before a class uses it", said, oldestTried, newestTried))
		return
	}
	k.add(OK, "podman", said)
}

// builderVersion is the version of buildah, which builds the images inside podman, or "" when it is not known: only the runner's own runtime is
// asked, once it has been set up, because podman makes its storage for whoever asks it, and this check changes nothing.
func (k *checkup) builderVersion() string {
	u, ok := k.c.Sys.Lookup(k.l.RunnerUser)
	if !ok || !k.c.Sys.IsRoot() || !k.c.Sys.Stat(fmt.Sprintf("/run/user/%d/podman/podman.sock", u.UID)).Exists {
		return ""
	}
	out, err := k.c.Sys.RunAs(k.l.RunnerUser, k.c.userEnv(u.UID, u.Home), "podman", "info", "--format", "{{.Host.BuildahVersion}}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// volume is the students' volume: mounted already, or what making it needs.
func (k *checkup) volume() {
	c, l := k.c, k.l
	switch {
	case ready(c):
		k.add(OK, "XFS volume", l.WorkDir+" is an XFS mount with project quotas")
	case !l.CreateVolume:
		k.add(Fail, "XFS volume", l.WorkDir+" is not an XFS mount with project quotas, and CREATE_XFS_VOLUME is no")
	default:
		if _, found := c.Sys.LookPath("mkfs.xfs"); !found {
			k.add(Fail, "program mkfs.xfs", "it makes the XFS volume (package xfsprogs)")
		}
		if l.VolumeDevice == "" {
			k.volumeFile()
		} else if _, mountedAs, mounted := mountOfDevice(c, l.VolumeDevice); mounted {
			k.add(Fail, "XFS device", l.VolumeDevice+" is mounted on "+mountedAs+" and is not formatted")
		} else if !c.Sys.Stat(l.VolumeDevice).Exists {
			k.add(Fail, "XFS device", l.VolumeDevice+" does not exist")
		}
	}
}

// volumeFile is what a volume file needs: the tools that make and mount it, and room for it to grow.
func (k *checkup) volumeFile() {
	c, l := k.c, k.l
	for _, tool := range []string{"mount", "truncate", "touch"} {
		if _, found := c.Sys.LookPath(tool); !found {
			k.add(Fail, "program "+tool, "it is needed to make and mount the volume file")
		}
	}
	size, _ := parseGiB(l.VolumeSize)
	if free, err := c.Sys.FreeBytes(l.VolumeFile); err == nil && free < 2<<30 {
		k.add(Fail, "room for the volume file", fmt.Sprintf("%s has %d MiB free", l.VolumeFile, free>>20))
	} else if err == nil && size > 0 && free < size<<30 {
		k.add(Warn, "room for the volume file", fmt.Sprintf("the file is %s and grows as it is used, but there are %d GiB free where it is: the volume fills the disk before it is full", l.VolumeSize, free>>30))
	} else {
		k.add(OK, "room for the volume file", l.VolumeSize+" (sparse: it takes disk as it is used)")
	}
}

func ready(c *Ctx) bool { ok, _ := volumeReady(c, c.L.WorkDir); return ok }

func parseGiB(size string) (int64, error) {
	if len(size) < 2 {
		return 0, fmt.Errorf("bad size")
	}
	n, err := strconv.ParseInt(size[:len(size)-1], 10, 64)
	if err != nil {
		return 0, err
	}
	switch size[len(size)-1] {
	case 'T':
		return n << 10, nil
	case 'G':
		return n, nil
	case 'M':
		return n >> 10, nil
	}
	return 0, fmt.Errorf("bad size")
}

// release is the first two numbers of a version: 4.9 of "podman version 4.9.3".
type release struct{ major, minor int }

func (r release) before(other release) bool {
	return r.major < other.major || r.major == other.major && r.minor < other.minor
}

func (r release) String() string { return fmt.Sprintf("%d.%d", r.major, r.minor) }

// podmanRelease reads the release from what `podman --version` says, or 0.0 when it does not say one.
func podmanRelease(version string) release {
	fields := strings.Fields(version)
	if len(fields) == 0 {
		return release{}
	}
	numbers := strings.SplitN(fields[len(fields)-1], ".", 3)
	if len(numbers) < 2 {
		return release{}
	}
	major, errMajor := strconv.Atoi(numbers[0])
	minor, errMinor := strconv.Atoi(numbers[1])
	if errMajor != nil || errMinor != nil {
		return release{}
	}
	return release{major, minor}
}

// Failed says whether any finding stops the configuration.
func Failed(findings []Finding) bool {
	for _, f := range findings {
		if f.Level == Fail {
			return true
		}
	}
	return false
}
