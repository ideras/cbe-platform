package portalctl

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"exam-platform/internal/imagecheck"
	"exam-platform/internal/portalctl/sys"
)

func findingsOf(t *testing.T, machine sys.System, config string) string {
	t.Helper()
	return findingText(Doctor(NewCtx(machine, values(t, config), &bytes.Buffer{})))
}

// Everything the check looks at, in the order it is said: on a machine that has it all, on one that has nothing, and for a server of
// question exams only, which needs none of the workspaces' tools.
func TestDoctorSaysWhatItLooksAtInOrder(t *testing.T) {
	f := machine()
	data, _ := f.ReadFile("/opt/cbe-portal/bin/cbe-agent")
	agent, err := imagecheck.InspectAgent(data, f.Arch())
	if err != nil {
		t.Fatal(err)
	}
	want := `  ok    systemd
  ok    program cbe-portal-server
  ok    program cbe-runner
  ok    program cbe-quota-helperd
  ok    program cbe-agent
  ok    room for the data: 1024 GiB free where /data/cbe-platform is
  ok    the agent: static, linux/amd64, sha256 ` + agent.Sum[:12] + `
  ok    podman: podman version 4.9.3 (/usr/bin/podman)
  ok    room for the volume file: 32G (sparse: it takes disk as it is used)
`
	if got := findingsOf(t, f, workspaceConfig); got != want {
		t.Errorf("a machine that has it all:\n%s\nwant:\n%s", got, want)
	}

	bare := sys.NewFake()
	for _, program := range []string{"systemctl", "useradd", "groupadd", "usermod", "id", "podman", "newuidmap", "newgidmap", "loginctl", "mkfs.xfs", "mount", "truncate", "touch"} {
		bare.Missing[program] = true
	}
	bare.Free["/data"] = 512 << 20
	_ = bare.Remove("/sys/fs/cgroup/cgroup.controllers")
	bare.Install("/opt/cbe-portal/bin/cbe-agent", "binary", 0o755)
	want = `  FAIL  systemd: this machine does not run systemd: the services are systemd units
  FAIL  program cbe-portal-server: /opt/cbe-portal/bin/cbe-portal-server is missing: the installer puts it there (reinstall), and WORKSPACE_ENABLED=no does not need the runner
  FAIL  program cbe-runner: /opt/cbe-portal/bin/cbe-runner is missing: the installer puts it there (reinstall), and WORKSPACE_ENABLED=no does not need the runner
  FAIL  program cbe-quota-helperd: /opt/cbe-portal/bin/cbe-quota-helperd is missing: the installer puts it there (reinstall), and WORKSPACE_ENABLED=no does not need the runner
  ok    program cbe-agent
  FAIL  program useradd: it is needed to make the accounts (package passwd or shadow-utils)
  FAIL  program groupadd: it is needed to make the accounts (package passwd or shadow-utils)
  FAIL  program usermod: it is needed to make the accounts (package passwd or shadow-utils)
  FAIL  program id: it is needed to make the accounts (package passwd or shadow-utils)
  FAIL  room for the data: /data/cbe-platform has 512 MiB free
  FAIL  the agent: /opt/cbe-portal/bin/cbe-agent cannot go in an image: it is not a Linux program (not an ELF file) (reinstall the installer of this machine)
  FAIL  podman: it is not installed: the container runtime of the workspaces (apt install podman uidmap)
  FAIL  program newuidmap: rootless containers need it (package uidmap)
  FAIL  program newgidmap: rootless containers need it (package uidmap)
  FAIL  control groups v2: /sys/fs/cgroup/cgroup.controllers is not there: the containers' limits need cgroup v2 (the default on current systems)
  FAIL  program loginctl: it is needed to let the runner's services outlive a login
  FAIL  program mkfs.xfs: it makes the XFS volume (package xfsprogs)
  FAIL  program mount: it is needed to make and mount the volume file
  FAIL  program truncate: it is needed to make and mount the volume file
  FAIL  program touch: it is needed to make and mount the volume file
  FAIL  room for the volume file: /data/cbe-platform/cbe-portal-work.img has 512 MiB free
`
	if got := findingsOf(t, bare, workspaceConfig); got != want {
		t.Errorf("a machine that has nothing:\n%s\nwant:\n%s", got, want)
	}

	want = `  ok    systemd
  ok    program cbe-portal-server
  ok    room for the data: 1024 GiB free where /var/lib/cbe-portal is
`
	if got := findingsOf(t, machine(), ""); got != want {
		t.Errorf("question exams only:\n%s\nwant:\n%s", got, want)
	}
}

// saying is a machine where some programs answer as they are told to: the key is the line they are run with.
type saying struct {
	*sys.Fake
	answers map[string]answer
}

type answer struct {
	out string
	err error
}

func (s saying) Run(name string, args ...string) (string, error) {
	if a, ok := s.answers[strings.TrimSpace(name+" "+strings.Join(args, " "))]; ok {
		return a.out, a.err
	}
	return s.Fake.Run(name, args...)
}

// podmanSays is a machine whose podman says it is another version.
func podmanSays(f *sys.Fake, version string) saying {
	return saying{f, map[string]answer{"podman --version": {out: version}}}
}

// What the check says of the container runtime, the control groups, the volume and the room for the images.
func TestDoctorOnTheRuntimeTheVolumeAndTheImages(t *testing.T) {
	device := "WORKSPACE_ENABLED=yes\nDATA_DIR=/data/cbe-platform\nCREATE_XFS_VOLUME=yes\nXFS_DEVICE=/dev/sdb1\nXFS_DEVICE_ERASE=yes\n"
	for _, test := range []struct {
		name, config string
		setup        func(f *sys.Fake) sys.System
		want, not    string
	}{
		{"an old podman", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman version 3.4.4\n") },
			"  FAIL  podman: version podman version 3.4.4 is too old: 4 or later\n", ""},
		{"a podman that does not say its version", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman\n") },
			"  ok    podman: podman (/usr/bin/podman)\n", ""},
		{"a podman with one number for a version", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman version 5\n") },
			"  ok    podman: podman version 5 (/usr/bin/podman)\n", ""},
		{"the newest podman it was tried with", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman version 5.7.1\n") },
			"  ok    podman: podman version 5.7.1 (/usr/bin/podman)\n", ""},
		{"a newer podman", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman version 5.10.0\n") },
			"  warn  podman: podman version 5.10.0 (/usr/bin/podman): this release of cbe-portalctl was tried with Podman 4.9 to 5.7; try an image with image install --test before a class uses it\n", ""},
		{"a podman of another major version", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman version 6.0.0-rc1\n") },
			"  warn  podman: podman version 6.0.0-rc1 (/usr/bin/podman): ", ""},
		{"an older podman that may do", workspaceConfig, func(f *sys.Fake) sys.System { return podmanSays(f, "podman version 4.3.1\n") },
			"  warn  podman: podman version 4.3.1 (/usr/bin/podman): ", ""},
		{"no memory controller", workspaceConfig, func(f *sys.Fake) sys.System {
			f.Install("/sys/fs/cgroup/cgroup.controllers", "cpuset cpu io pids\n", 0o444)
			return f
		}, "  FAIL  control groups v2: the memory controller is not available\n", "the cpu controller"},
		{"a volume that is ready", workspaceConfig, func(f *sys.Fake) sys.System {
			f.AddMount("/dev/loop3", "/data/cbe-platform/work", "xfs", "rw,prjquota")
			return f
		}, "  ok    XFS volume: /data/cbe-platform/work is an XFS mount with project quotas\n", "room for the volume file"},
		{"no volume, and none to be made", "WORKSPACE_ENABLED=yes\nDATA_DIR=/data/cbe-platform\n", func(f *sys.Fake) sys.System { return f },
			"  FAIL  XFS volume: /data/cbe-platform/work is not an XFS mount with project quotas, and CREATE_XFS_VOLUME is no\n", "mkfs.xfs"},
		{"a device that is mounted", device, func(f *sys.Fake) sys.System {
			f.Install("/dev/sdb1", "", 0o660)
			f.AddMount("/dev/sdb1", "/mnt/data", "ext4", "rw")
			return f
		}, "  FAIL  XFS device: /dev/sdb1 is mounted on /mnt/data and is not formatted\n", "room for the volume file"},
		{"a device that is not there", device, func(f *sys.Fake) sys.System { return f },
			"  FAIL  XFS device: /dev/sdb1 does not exist\n", "program touch"},
		{"a device that is there", device, func(f *sys.Fake) sys.System { f.Install("/dev/sdb1", "", 0o660); f.Missing["touch"] = true; return f },
			"  ok    podman: podman version 4.9.3 (/usr/bin/podman)\n", "XFS device"},
		{"little room for the images", workspaceConfig + "CONTAINER_STORAGE_DIR=/srv/images\n", func(f *sys.Fake) sys.System {
			f.Free["/srv"] = 8 << 30
			return f
		}, "  warn  room for the images: 8 GiB free where /srv/images is: an image with Python's libraries is several GB\n", ""},
		{"room for the images", workspaceConfig + "CONTAINER_STORAGE_DIR=/srv/images\n", func(f *sys.Fake) sys.System { return f },
			"  ok    room for the volume file", "room for the images"},
	} {
		got := findingsOf(t, test.setup(machine()), test.config)
		if !strings.Contains(got, test.want) || test.not != "" && strings.Contains(got, test.not) {
			t.Errorf("%s:\n%s", test.name, got)
		}
	}
}

// On a server that is configured, the runner's own runtime says which buildah it builds with. It is asked of that account only, and only once its
// runtime is there: podman makes a storage for whoever asks it, and doctor changes nothing.
func TestDoctorSaysTheBuilderOfAServerThatIsConfigured(t *testing.T) {
	f := withConfig(workspaceConfig)
	f.Calls = nil
	findingsOf(t, f, workspaceConfig)
	if calls := strings.Join(f.Calls, "\n"); strings.Contains(calls, "podman info") {
		t.Errorf("podman was asked before the server was configured:\n%s", calls)
	}
	if code, s := command(f, "", false, "configure", "--config", "/root/cbe.conf", "--yes"); code != 0 {
		t.Fatalf("%s\n%s", s.out.String(), s.err.String())
	}
	f.Calls = nil
	const with = "  ok    podman: podman version 4.9.3 (/usr/bin/podman), buildah 1.33.7\n"
	if got := findingsOf(t, f, workspaceConfig); !strings.Contains(got, with) {
		t.Errorf("the builder is not said:\n%s", got)
	}
	if calls := strings.Join(f.Calls, "\n"); !strings.Contains(calls, "[cbe-runner] podman info --format {{.Host.BuildahVersion}}") {
		t.Errorf("the runner's account was not asked:\n%s", calls)
	}
	const without = "  ok    podman: podman version 4.9.3 (/usr/bin/podman)\n"
	f.Failures["podman info"] = errors.New("exit status 125")
	if got := findingsOf(t, f, workspaceConfig); !strings.Contains(got, without) {
		t.Errorf("a runtime that does not answer:\n%s", got)
	}
	delete(f.Failures, "podman info")
	f.Root = false
	if got := findingsOf(t, f, workspaceConfig); !strings.Contains(got, without) {
		t.Errorf("somebody who is not root cannot ask the runner's account:\n%s", got)
	}
}
