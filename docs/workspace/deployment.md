> **Installing a server?** Use the installer and the configurator: [`docs/deployment-linux.md`](../deployment-linux.md). This document explains how the pieces work and why.

# Deploying workspace exams

How the pieces of a workspace exam are set up on the container host, which is also the exam server's computer. The plan is
`.agents/WORKSPACE-PLAN.md`; the reasons for each choice are in `DECISIONS.md` (P3-1 to P3-21). The installer and `cbe-portalctl configure` make all of
it ([deployment-linux.md](../deployment-linux.md)); `INSTALL_DIR` and `DATA_DIR` below are the keys of its configuration (`/opt/cbe-portal` and
`/var/lib/cbe-portal` by default), and the accounts are `SERVER_USER`, `RUNNER_USER` and `IPC_GROUP` (`cbe-server`, `cbe-runner`, `cbe-ipc`).

## What runs, and as whom

```
 student's application ──HTTPS/WebSocket──▶  cbe-portal-server     (account cbe-server)
                                              │  the exam server: login, relay, snapshots, supervisor
                                              │  HTTP + secret over  DATA_DIR/ipc/runner.sock
                                              ▼
                                            cbe-runner              (account cbe-runner, a user service)
                                              │  the only holder of the container runtime's socket
                                              │  ├── rootless Podman  (/run/user/<uid>/podman/podman.sock)
                                              │  ├── cbe-quota-helperd  (root; /run/cbe-quota/helper.sock; serves only cbe-runner)
                                              │  └── each container's agent  (DATA_DIR/run/<session>/agent.sock)
                                              ▼
                                            one container per student: cbe-agent as PID 1, a terminal, /work
```

| Process | Account | Can do | Cannot do |
|---|---|---|---|
| `cbe-portal-server` | `cbe-server` (no login) | Talk to the runner's socket; write its own folder. | Reach the runtime's socket, the runner's folders, the students' folders. |
| `cbe-runner` | `cbe-runner` (lingering user service) | Use rootless Podman; make the agents' folders; ask the quota helper. | Anything as root. |
| `cbe-quota-helperd` | root (system service, sandboxed) | Make and remove `DATA_DIR/work/<session>` with an XFS project quota. | Serve anyone but `cbe-runner`. |
| the student's program | uid 1000 in a user namespace | Its own `/work`. | The network, the host, other containers, a larger disk or process count than its limits. |

## Folders

| Folder | Owner and mode | What is in it |
|---|---|---|
| `DATA_DIR/work` | root; the XFS volume (`prjquota`) | One quota folder per session, mode 0700, owned by the container's mapped student. Made by the quota helper. |
| `DATA_DIR/ipc` | `cbe-runner:cbe-ipc`, 2710 | `runner.sock` and `runner.secret`. A member of `cbe-ipc` reaches them by name and cannot list the folder. |
| `DATA_DIR/run` | `cbe-runner`, 0700 | One folder per session (mode 0777 inside the private parent) for the agent's socket. |
| `DATA_DIR/runner` | `cbe-runner`, 0700 | What the runner knows about each container, as a small file per session. |
| `DATA_DIR/server` | `cbe-server`, 0700 | The server's database, screenshots, admin token and `workspace/` (bundles, blobs, snapshots). |
| `INSTALL_DIR/etc/runner.json` | root, 0644 | The runner's settings (below), written by `cbe-portalctl configure`, which keeps the keys it does not set; `image install` adds to its `images`. |

## Installing

The installer puts the programs in `INSTALL_DIR/bin`, and `cbe-portalctl configure` makes the accounts, the folders above, the XFS volume, the units
(the runner's is a user unit of `cbe-runner`, with lingering), the limits of the runner's control group and the runner's settings; `sudo cbe-portalctl
image install cbe/cpp20 images/cpp20 --restart` installs the course image ([deployment-linux.md](../deployment-linux.md)). The manual setup of Phases 3
to 8 (`deploy/workspace/install.sh`, `limits.sh`, their `runner.json` and units) was removed once the installer had replaced it.

The server's unit runs it with `NoNewPrivileges`, a read-only system, only its own folder writable, the IPC folder read-only and no capabilities; it was
checked against the real runner. **The server's flags for workspace exams** (they are all off unless `-runner-socket` is given):

| Flag | Default | Meaning |
|---|---|---|
| `-runner-socket`, `-runner-secret-file` | none | The runner's socket and the file with the shared secret. Both or neither. |
| `-workspace-dir` | `data/workspace` | Starter and grading bundles, snapshot blobs and manifests. |
| `-workspace-retention` | 48h | How long a frozen workspace's container is kept after its exam; its snapshots stay. |
| `-workspace-snapshot-every` | 60s | The periodic snapshot interval for exams that set none (10s at least). |
| `-workspace-max-cpu`, `-workspace-max-memory-mb`, `-workspace-max-disk-mb` | 2, 2048, 500 | The most an exam may ask for each student. The runner has its own maximums too. |
| `-workspace-grade-parallel` | 2 | How many grading runs the server has going at once (1 to 32). The runner bounds them again (`grade_parallel`); the lower rules. |
| `-workspace-grade-timeout` | 5m | How long a grading run may take for an exam that sets no `grade_timeout` (10s to 30m). |

## The runner's settings (`INSTALL_DIR/etc/runner.json`)

| Key | Example | Meaning |
|---|---|---|
| `socket`, `socket_group`, `secret_file` | `DATA_DIR/ipc/runner.sock`, `cbe-ipc`, `…/runner.secret` | Where the API listens, who may connect, and the shared secret (made on first start). |
| `runtime_socket` | `unix:///run/user/<uid>/podman/podman.sock` | The container runtime. Only the runner opens it. Left out, it is the rootless Podman of the account the runner runs as, whatever uid `cbe-runner` got; `cbe-portalctl configure` writes that account's. |
| `quota_socket`, `work_root`, `run_root`, `state_root` | see the file | The quota helper and the three folders above. |
| `images` | `{"cbe/cpp20": "localhost/cbe-course/cbe/cpp20:latest"}` | **The approved images**: the name an exam uses, and the runtime's reference. An exam that names any other image is refused at import and again at `container.create`. |
| `custom_base`, `base_registries`, `agent_binary` | `true`, `[]` (any registry), `""` | **Exams with a base image of their own** (`images.md`). `custom_base` false refuses them (the failure *policy*); `base_registries` lists the registries their `FROM`s may name; `agent_binary` is the static `cbe-agent` the runner puts in every image it finishes (the installer sets it to `/opt/cbe-portal/bin/cbe-agent`, and the configurator keys `ALLOW_CUSTOM_BASE` and `BASE_REGISTRIES` write the other two). |
| `max`, `default` | cpu 2, memory 2048, disk 500; 1, 1024, 100 | The largest limits an exam may ask for, and what it gets for a limit it leaves out. |
| `pids`, `inodes`, `tmp_mb`, `stop_seconds` | 256, 20000, 64, 5 | Fixed for every container. |
| `grade_root` | `DATA_DIR/grading` | Where a grading run's copy of the hidden bundle is for as long as the run lasts. Private to the runner (`configure` makes it, mode 0700). |
| `build_max_seconds`, `build_memory_mb` | 900, 2048 | **Phase 7** (`images.md`): the longest an image build may last (a request may ask for less, from 10 s), and the memory the steps of a build may use together (enforced: a step over it is killed). One build runs at a time. |
| `host_memory_mb` | 0 | **Phase 8**: the most memory (MiB) the **limits** of the student containers (made, running or frozen) may add up to. The runner refuses to make a container that would go over it (503, and the student's workspace fails with the reason, which the proctor sees). Every container may use its whole limit at once, so this is what keeps forty of them from taking a machine that also runs the exam server and its owner's desktop. **0 is 70% of the machine's memory** (44,838 MiB on a machine of 64 GiB, which holds forty students at the default 1 GiB). `cbe-portalctl configure` sizes the control group's ceiling from it. |
| `grade_parallel`, `grade_max_seconds`, `grade_output_bytes` | 2, 1800, 262144 | How many gradings run at once (1 to 32), the longest a run may be asked to last, and the most of each of a run's two output streams that is kept. |

**The control group's limits (Phase 8).** Every container, the runner, the runtime and the image builds run in one control group, the `cbe-runner` user's slice. `cbe-portalctl configure` writes its limits to `/etc/systemd/system/user-<uid>.slice.d/cbe-limits.conf` (run it again after changing `host_memory_mb`); they replaced the spike's backstop (a hard cap of 400% CPU, 16 GiB and 6,000 tasks, `P0-11`):

| Setting | Value | Why |
|---|---|---|
| `CPUWeight` | 50 | Under contention the exam server, the proctor's application and the desktop of the machine's owner (weight 100) win two to one; an idle machine still gives the students every core. The spike's hard cap made a class wait for cores the machine was not using. |
| `MemoryMax` | the budget + 9,216 MiB | The budget, and room for two grading runs, one image build and the runtime. Over it the out-of-memory killer acts inside the slice, not on the machine. |
| `MemorySwapMax`, `TasksMax` | 0, 12,000 | No swap for the students; forty containers at their 256 processes each, and the runtime. |

**Upgrading** is the installer's and the configurator's: [deployment-linux.md](../deployment-linux.md), "Upgrading".

## The runner's API

Each request carries `Authorization: Bearer <secret>`. Bodies are strict JSON; a field that is not listed is a 400.

| Request | Operation | Answers |
|---|---|---|
| `GET /v1/ping` | is the runner there | 200 |
| `POST /v1/containers` `{session, exam, image, resources}` | `container.create` | 200 status; 400 bad request or a limit over the maximum; 403 image not approved; 409 the session has a container for another exam or image |
| `PUT /v1/containers/{session}/seed` (a tar) | `container.seed` (P3-4) | 200; 409 when seeded already or started |
| `POST /v1/containers/{session}/{start,pause,unpause,stop,remove}` | the lifecycle | 200; 404; 409; starting a retired container is 503 when the budget has no room for it |
| `POST /v1/containers/{session}/retire` | `container.retire` (SLOT-1): for a session that is over, stops the container and takes it off the memory budget; `/work` stays | 200; 404 |
| `GET /v1/containers` | `container.list` (SLOT-3): every container the runner has (session, exam, state, memory limit, whether it holds part of the memory budget) and every note whose container is gone, with the budget and what is counted against it; changes nothing | 200 |
| `GET /v1/containers/{session}` | `container.status` (state, agent heartbeat, limits) | 200; a session with nothing is `state: missing` |
| `GET /v1/containers/{session}/stats`, `GET /v1/exams/{exam}/stats` | `container.stats` | 200; 404 |
| `GET /v1/containers/{session}/archive?path=/work/.` | `container.archive` (a tar stream; only paths under `/work`) | 200; 400; 404 |
| `GET /v1/containers/{session}/agent` with `Upgrade: cbe-agent/1` | `agent.connect` (the connection becomes the agent's socket) | 101; 423 when the container is paused; 409 when it is not running |
| `GET /v1/images?name=` | `image.inspect` | 200 `{approved, present}` |
| `POST /v1/grading` (`multipart/form-data`: `request`, `submission`, `grading`) | `grading.run` (Phase 6, `grading.md`) | 200 the run's result, whatever way it ended; 400 a request or archive that is not what it takes, or a bundle with no runnable `grade`; 403 image not approved |
| `POST /v1/images/build` (`multipart/form-data`: `request`, `context`) | `image.build` (Phase 7, `images.md`): the exam's build context (a tar with a `Containerfile`) is built on the approved course image | 200 **with a stream** (`application/x-ndjson`, one JSON object a line): `{"log": "…"}` for what the build printed (a few times a second, so the exam server can show it while the build goes), then `{"result": {…}}` as the last line, whatever way the build ended (`ok`, `failure`, `message`, the log, the base's digest, the tag, `cached`); a failure of the runner's own after the stream began is `{"error": "…", "status": 500}`; **400** a request or context the runner cannot take (a bad exam ID, no `Containerfile`, a link out of the context, over 22 MiB) and **403** image not approved, as an HTTP status before the stream begins. Closing the connection ends the build. |
| `GET /v1/images?name=cbe-exam/<exam>:<build>` | `image.inspect` of an exam's built image: `approved` when the image was built for that exam and that hash, `present` when the runtime has it | 200 |
| `POST /v1/images/remove` | `image.remove` (SLOT-4): `{"name": "cbe-exam/<exam>:<build>"}` takes away an exam's built image, and nothing else: another name is a 400, an image that was not built for that exam is a 403, one that is not there is a 200, and one a container uses stays | 200; 400; 403 |
| `container.create`, `grading.run` | take an optional `build` (16 hex) beside `image` | with it the runner uses the exam's built image and refuses another exam's (403), or one that is not there (404) |

Everything else is 404 or 405. A 401 means the secret was wrong.

## Restarts

- **The exam server restarts:** its sessions are in its database, the containers keep running. At the next login, connection or supervisor round it finds each workspace `ready` and asks the runner for it; nothing is created or restarted.
- **The runner restarts:** the containers are not its children (`KillMode=process`) and keep running. It reads its files, asks the runtime what exists and connects to each running agent again. The server's connections to the agents drop and the relay reconnects.
- **The machine reboots:** `cbe-runner` has lingering, so its service and Podman's socket start without a login. The containers do not survive a boot, but they stay in Podman's storage as stopped containers and `/work` stays on the volume. Once the exam server is running again (its unit starts it after the quota helper), its supervisor finds each session's container ended and brings it back like an agent that ended: it snapshots the files (`agent_loss`), starts the container on the same `/work` and counts the loss. The end-to-end test shows this by restarting the runtime's user manager, which takes every container down as a boot does (phase C); **a real reboot during an exam is still to be rehearsed in Phase 8.** A finished session's container is retired (stopped), not paused, so there is nothing of it to bring back, and it stays off the memory budget whatever Podman calls its state after the boot (SLOT-1).
- **A student's agent ends (they typed `kill -TERM 1`):** the container exits, the supervisor snapshots and starts it again on the same `/work` within a few seconds.

## Looking at it

```sh
journalctl -u cbe-quota-helper                                   # the helper
sudo -u cbe-runner env XDG_RUNTIME_DIR=/run/user/$(id -u cbe-runner) journalctl --user -u cbe-runner     # the runner
sudo -u cbe-runner env XDG_RUNTIME_DIR=/run/user/$(id -u cbe-runner) podman ps  # the containers (names cbe-<exam>-<session>)
```

A session's workspace as the proctor would see it: `GET /admin/workspace/session/{id}` (state, restarts of the agent, the snapshots) and `GET /admin/workspace/snapshot/{id}/tar` for the files of one snapshot, with the admin token.

## The tests that need this host

They need a server set up by the installer and `cbe-portalctl configure` for workspace exams, and most need the course image (`sudo cbe-portalctl
image install cbe/cpp20 images/cpp20 --restart`). `deploy/workspace/host.sh` reads the installation (`INSTALL_DIR/etc/runner.json` and
`cbe-portal.conf`; `CBE_INSTALL_DIR` names another), so no test names a folder or an account of its own. They use the server's own runtime, quota
helper and volume: they run only while no container of the installed runner is running and no image is being built, and whoever runs one makes sure
no class, grading or build starts until it ends. Every one but the two that restart (below) starts a **private** runner (its own socket, secret and
folders), restarts nothing, and removes what it made: a private runner's leftovers are removed only when it has a note of them, never a container the
installed runner has one of. They use `sudo` without a password.

| Script | Does |
|---|---|
| `sudo cbe-portalctl image test cbe/cpp20 images/cpp20` | An installed image in a workspace the runner makes, through its agent: the checks every image passes and the course's own (`images/cpp20/checks`). |
| `scripts/ci/test_image_build.sh` | `image check` and `image install` with the Podman of the machine and no server installed: CI runs it with each release the platform is tried with. Only in a virtual machine: it makes an account. |
| `deploy/workspace/test-imagecheck.sh` | `cbe-portalctl image check` against the runner account's Podman: a good package, the Containerfile's rules, the server's decisions (`CBE_IMAGECHECK_NET=1` adds a Redis base, refused for its volume). |
| `deploy/workspace/test-imageinstall.sh` | `image install` and `image list` into a scratch installation, then the course-image path in a real container, and `image test` of the class image (an Alpine base) against a private runner. |
| `deploy/workspace/test-ownbase.sh` | Exams with a base image of their own (`images.md`): real builds, the finishing layer, the self test, real containers (`CBE_OWNBASE_NET=1` adds Python and Redis). |
| `deploy/workspace/test-security.sh` | The runner's real-runtime tests (`internal/runner/integration_test.go`, with the Phase 8 security subtest: links that lead out of `/work`, mounts, privileges and the limit on files) against a private runner. |
| `deploy/workspace/test-grading.sh` | Phase 6 (`grading.md`): grading with nothing replaced. Grades the example package's three students in real containers, holds misbehaving grade programs (no network, a read-only `/grading` and root, a run that does not end, runs out of memory or floods) and runs forty at once, two at a time. About two minutes; reports whatever it finds left (nothing, so far). |
| `deploy/workspace/test-image.sh` | Phase 7 (`images.md`): an exam's own image with nothing replaced. Real image builds from the course image and real containers: publishing refused until built; the log records the course image's digest; cache hit and rebuild; the exam's student compiles against a library the course image does not have, with no network, and is graded there; another exam has no such library and cannot be given the image; a `FROM` that is not the exam's image, and a changed user, entrypoint, command, working folder or agent, all fail with their reasons; a build is stopped at its time and at its memory limit and builds run one at a time; reports what it left (nothing). `CBE_E2E_APT=1` also builds a library from the Ubuntu snapshot over HTTPS (needs the network; about six minutes in all instead of two). It removes the images it built. |
| `deploy/workspace/test-load.sh` | Phase 8 (`load-test.md`): forty simulated students take a workspace exam on a throwaway exam server for half an hour (`CBE_LOAD_STUDENTS`, `CBE_LOAD_DURATION`), with the machine read every ten seconds; keeps `load-report.md`, `load-summary.json` and `load-machine.csv`. The machine is for nothing else meanwhile. |
| `CBE_ALLOW_RESTART=1 deploy/workspace/test-runner.sh` | The runner's real-runtime tests against the **installed** runner, which it restarts to check it finds its containers again. For a test host. |
| `CBE_ALLOW_RESTART=1 deploy/workspace/test-server.sh` | The server's binary as `cbe-server` against the installed runner: login, files, terminals, Run and Check, abuse, an agent that ends, a restarted server, a restarted runner and a restarted user manager of the runner's account (which stops every container), the deadline. About four minutes; removes everything it made. For a test host. |
| `deploy/workspace/test-server.sh --manual [address]` | Not a test, and it restarts nothing: a throwaway exam server for a person to try the applications against (the focus-loss script). It listens on `127.0.0.1:8090` unless given an address (`0.0.0.0:8090`, or the host's address on a virtual machine's network), has its own database, a class of three students (accounts `0001` to `0003`) and the example package published (PIN and admin token are printed), and runs until Ctrl+C, when it removes what the students made. It never touches the server on `:8080`. |
| `deploy/workspace/fuzz.sh [duration]` | Phase 8: every decoder a student or an agent can reach, five minutes each by default (`security-checklist.md`). Needs no host: only Go. |

**The two that restart** (`test-runner.sh`, `test-server.sh`) restart the installed runner, and `test-server.sh` the runner account's user manager too,
which stops every container of the server and cuts every student's connection: they run only with `CBE_ALLOW_RESTART=1` and while no container of the
runner is running, so they are for a test host or a server nobody is using.
