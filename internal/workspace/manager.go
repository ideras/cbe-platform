package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"exam-platform/internal/runner"
)

// RunnerAPI is what the exam server asks of cbe-runner; runner.Client is it.
type RunnerAPI interface {
	Create(ctx context.Context, req runner.CreateRequest) (runner.Status, error)
	Seed(ctx context.Context, session string, bundle io.Reader) (runner.Status, error)
	Start(ctx context.Context, session string) (runner.Status, error)
	Pause(ctx context.Context, session string) (runner.Status, error)
	Unpause(ctx context.Context, session string) (runner.Status, error)
	Stop(ctx context.Context, session string) (runner.Status, error)
	// Retire stops the container of a session that is over and takes it off the runner's memory budget.
	Retire(ctx context.Context, session string) (runner.Status, error)
	Remove(ctx context.Context, session string) error
	// List is container.list: every container the runner has, and its memory budget.
	List(ctx context.Context) (runner.Listing, error)
	Status(ctx context.Context, session string) (runner.Status, error)
	Stats(ctx context.Context, session string) (runner.Stats, error)
	ExamStats(ctx context.Context, exam string) ([]runner.Stats, error)
	Archive(ctx context.Context, session, path string) (io.ReadCloser, error)
	ConnectAgent(ctx context.Context, session string) (net.Conn, error)
	ImageInspect(ctx context.Context, name string) (runner.ImageStatus, error)
	// Grade is grading.run (Phase 6): a submission and the grading bundle, two tar archives, go to a fresh container.
	Grade(ctx context.Context, req runner.GradeRequest, submission, bundle io.Reader) (runner.GradeResult, error)
	// BuildImage is image.build (Phase 7): the exam's build context, a tar archive, is built on its course image. onLog is given what the build prints
	// as it prints it.
	BuildImage(ctx context.Context, req runner.BuildRequest, buildContext io.Reader, onLog func(text string)) (runner.BuildResult, error)
	// RemoveImage is image.remove: an exam's built image, by its name (cbe-exam/EXAM:BUILD). One that is not there is not an error.
	RemoveImage(ctx context.Context, name string) error
}

// ErrImageNotBuilt is returned when a container or a grading run is wanted for an exam whose image has not been built.
var ErrImageNotBuilt = errors.New("workspace: the exam's image has not been built")

// currentBuild is the build an exam's containers and grading runs are made from: the latest good build of its image bundle. It is "" for an
// exam that has no image folder (it runs in the course image), and ErrImageNotBuilt for one that has one and was not built.
func (m *Manager) currentBuild(ctx context.Context, exam ExamRecord) (string, error) {
	if exam.ImageHash == "" {
		return "", nil
	}
	record, err := m.opts.Repo.LatestImageBuild(ctx, exam.ExamID, exam.ImageHash)
	if errors.Is(err, ErrNotFound) {
		return "", ErrImageNotBuilt
	}
	if err != nil {
		return "", err
	}
	return record.Hash, nil
}

var _ RunnerAPI = (*runner.Client)(nil)

// Options are what a Manager is made of.
type Options struct {
	Repo   Repository
	Runner RunnerAPI
	Blobs  Blobs
	Logger *slog.Logger
	Now    func() time.Time
	// SnapshotEvery is the interval of periodic snapshots when the exam does not set one (decision D8: 60 seconds). Tick is how often
	// the supervisor looks at every session. HeartbeatTimeout is how long an agent may be silent before it is taken for lost.
	SnapshotEvery    time.Duration
	Tick             time.Duration
	HeartbeatTimeout time.Duration
	// Retention is how long a frozen container is kept after the exam ended before it is removed (its snapshots stay).
	Retention time.Duration
	Limits    SnapshotLimits
	// ReadyTimeout is how long provisioning waits for the agent to come up.
	ReadyTimeout time.Duration
	// TranscriptDir is where terminal transcripts are written. Without it there are none.
	TranscriptDir string
	// ControlRate is how many control messages a second one student's connection may send (and ControlBurst the burst); zero is the
	// default of limiter.go. The fuzz targets raise it, so that the decoder and not the limit is what they test.
	ControlRate, ControlBurst float64
}

func (o *Options) fill() {
	if o.Logger == nil {
		o.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SnapshotEvery <= 0 {
		o.SnapshotEvery = 60 * time.Second
	}
	if o.Tick <= 0 {
		o.Tick = 2 * time.Second
	}
	if o.HeartbeatTimeout <= 0 {
		o.HeartbeatTimeout = 20 * time.Second
	}
	if o.Retention <= 0 {
		o.Retention = 48 * time.Hour
	}
	if o.Limits.MaxFiles == 0 {
		o.Limits = DefaultSnapshotLimits()
	}
	if o.ReadyTimeout <= 0 {
		o.ReadyTimeout = 45 * time.Second
	}
	if o.ControlRate <= 0 {
		o.ControlRate, o.ControlBurst = controlRate, controlBurst
	}
	if o.ControlBurst <= 0 {
		o.ControlBurst = o.ControlRate * 2
	}
}

// Manager keeps every workspace session's container in step with the session: it makes it when the student logs in, watches it while
// the exam lasts, takes the snapshots, and freezes it when the time is up.
type Manager struct {
	opts      Options
	Snapshots *Snapshots

	mu     sync.Mutex
	locks  map[string]*sync.Mutex
	relays map[string]*relay
	silent map[string]int
	// activity is when each student last did something through the workspace; recorders are the transcript recorders of the sessions
	// that have a running container.
	activity  map[string]time.Time
	recorders map[string]*recorder
	// retired are the sessions whose containers this server has already had retired, or has nothing left to do with, so that the
	// runner is asked once. settling says when a failed workspace may be tried again (settle.go).
	retired  map[string]bool
	settling map[string]time.Time

	statsMu sync.Mutex
	stats   map[string]runner.Stats
	statsAt time.Time
}

// NewManager makes the manager of the exam server's workspace sessions.
func NewManager(opts Options) *Manager {
	opts.fill()
	return &Manager{opts: opts, Snapshots: NewSnapshots(opts.Repo, opts.Blobs, opts.Runner, opts.Limits, opts.Now), locks: map[string]*sync.Mutex{}, relays: map[string]*relay{}, silent: map[string]int{}, activity: map[string]time.Time{}, recorders: map[string]*recorder{}, retired: map[string]bool{}, settling: map[string]time.Time{}}
}

func (m *Manager) lock(session string) func() {
	m.mu.Lock()
	l := m.locks[session]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[session] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// ErrOver means the session's time is up: no container is made for it, and none is opened to it.
var ErrOver = errors.New("workspace: the exam is over for this session")

// ErrLocked means the session is locked: its workspace is not shown and no connection is taken, as the questions of a locked question
// exam are not sent.
var ErrLocked = errors.New("workspace: the exam is locked")

// IsWorkspaceSession says whether a session belongs to a workspace exam.
func (m *Manager) IsWorkspaceSession(ctx context.Context, session string) (bool, error) {
	if _, err := m.opts.Repo.Session(ctx, session); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// OnLogin is called when a student has logged in. For a workspace exam it starts making their container, without making the login
// wait for it; the connection to the workspace waits for it instead.
func (m *Manager) OnLogin(session string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if ok, err := m.IsWorkspaceSession(ctx, session); err != nil || !ok {
			if err != nil {
				m.opts.Logger.Error("workspace: login", "session", session, "error", err)
			}
			return
		}
		if _, err := m.Ensure(ctx, session); err != nil && !errors.Is(err, ErrOver) {
			m.opts.Logger.Error("workspace: the container could not be made", "session", session, "error", err)
		}
	}()
}

// Ensure makes sure a workspace session has a container that is running with its agent up, making it (with the starter in /work) the
// first time. It is safe to ask again at any moment, from any number of places: a container that is there is left as it is.
func (m *Manager) Ensure(ctx context.Context, session string) (SessionInfo, error) {
	defer m.lock(session)()
	info, err := m.opts.Repo.EnsureSession(ctx, session, m.opts.Now())
	if err != nil {
		return info, err
	}
	now := m.opts.Now()
	if info.Over(now) || info.State == StateFrozen || info.State == StateRemoved {
		return info, ErrOver
	}
	if info.State == StateReady {
		status, err := m.opts.Runner.Status(ctx, session)
		if err == nil {
			switch status.State {
			case runner.StateRunning:
				m.startRecorder(session)
				return info, nil
			case runner.StatePaused:
				if _, err := m.opts.Runner.Unpause(ctx, session); err != nil {
					return info, err
				}
				return info, nil
			case runner.StateExited, runner.StateCreated:
				// The agent was lost (the student ended it, or it failed): the same path as the supervisor's, so that wherever it is noticed
				// first the files are snapshotted, the container is started again on the same volume, and it is counted and told.
				if err := m.restart(ctx, info, "the container ended", false); err != nil {
					return info, err
				}
				return m.opts.Repo.Session(ctx, session)
			}
		}
	}
	return m.provision(ctx, info)
}

func (m *Manager) provision(ctx context.Context, info SessionInfo) (SessionInfo, error) {
	fail := func(err error) (SessionInfo, error) {
		_ = m.opts.Repo.SetState(ctx, info.SessionID, StateFailed, err.Error(), m.opts.Now())
		info.State, info.Failure = StateFailed, err.Error()
		return info, err
	}
	// A container made anew is one the supervisor has to look at again.
	m.setRetired(info.SessionID, false)
	m.setSettleAfter(info.SessionID, time.Time{})
	if err := m.opts.Repo.SetState(ctx, info.SessionID, StateProvisioning, "", m.opts.Now()); err != nil {
		return info, err
	}
	exam, err := m.opts.Repo.Exam(ctx, info.ExamID)
	if err != nil {
		return fail(err)
	}
	settings := exam.Document.Workspace
	build, err := m.currentBuild(ctx, exam)
	if err != nil {
		return fail(fmt.Errorf("the exam's own image has not been built: ask the proctor to build it (%w)", err))
	}
	status, err := m.opts.Runner.Create(ctx, runner.CreateRequest{Session: info.SessionID, Exam: info.ExamID, Image: settings.Image, Build: build,
		Resources: runner.Resources{CPU: settings.Resources.CPU, MemoryMB: settings.Resources.MemoryMB, DiskMB: settings.Resources.DiskMB}})
	if err != nil {
		return fail(fmt.Errorf("creating the container: %w", err))
	}
	if !status.Seeded {
		starter, err := m.opts.Blobs.Open(exam.StarterHash)
		if err != nil {
			return fail(fmt.Errorf("the starter bundle: %w", err))
		}
		_, err = m.opts.Runner.Seed(ctx, info.SessionID, starter)
		starter.Close()
		if err != nil {
			return fail(fmt.Errorf("putting the starter in /work: %w", err))
		}
	}
	if _, err := m.opts.Runner.Start(ctx, info.SessionID); err != nil {
		return fail(fmt.Errorf("starting the container: %w", err))
	}
	if err := m.waitAgent(ctx, info.SessionID); err != nil {
		return fail(err)
	}
	if err := m.opts.Repo.SetState(ctx, info.SessionID, StateReady, "", m.opts.Now()); err != nil {
		return info, err
	}
	m.opts.Logger.Info("workspace ready", "session", info.SessionID, "exam", info.ExamID)
	m.startRecorder(info.SessionID)
	return m.opts.Repo.Session(ctx, info.SessionID)
}

// waitAgent waits until the runner has heard the agent.
func (m *Manager) waitAgent(ctx context.Context, session string) error {
	deadline := time.Now().Add(m.opts.ReadyTimeout)
	for {
		status, err := m.opts.Runner.Status(ctx, session)
		if err == nil && status.State == runner.StateRunning && status.Agent.Connected && !status.Agent.LastSeen.IsZero() {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the agent did not come up within %s (container %s)", m.opts.ReadyTimeout, status.State)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// ClientStatus is what a student's application is told about its workspace (the ws.status message of section 6). It never says why a
// workspace failed: the reason can name the runner or a path, and is for the proctor (AdminSession).
type ClientStatus struct {
	// State is preparing, running, restarting, frozen, ended or failed.
	State           string     `json:"state"`
	LastSnapshotAt  *time.Time `json:"last_snapshot_at,omitempty"`
	DeadlineAt      time.Time  `json:"deadline_at"`
	SecondsLeft     int64      `json:"seconds_left"`
	AgentRestarts   int        `json:"agent_restarts"`
	TerminalAllowed bool       `json:"terminal"`
}

// Status describes a session's workspace to its student.
func (m *Manager) Status(ctx context.Context, session string) (ClientStatus, error) {
	info, err := m.opts.Repo.Session(ctx, session)
	if err != nil {
		return ClientStatus{}, err
	}
	now := m.opts.Now()
	status := ClientStatus{LastSnapshotAt: info.LastSnapshotAt, DeadlineAt: info.Deadline(), AgentRestarts: info.AgentRestarts}
	if left := info.Deadline().Sub(now); left > 0 {
		status.SecondsLeft = int64(left / time.Second)
	}
	switch {
	case info.State == StateFailed:
		status.State = "failed"
	case info.State == StateFrozen || info.State == StateRemoved:
		status.State = "frozen"
	case info.Over(now):
		status.State = "ended"
	case info.LockedAt != nil:
		status.State = "locked"
	case info.State == StateReady:
		status.State = "running"
		if running, err := m.opts.Runner.Status(ctx, session); err != nil || running.State != runner.StateRunning || !running.Agent.Connected {
			status.State = "restarting"
		}
	default:
		status.State = "preparing"
	}
	if exam, err := m.opts.Repo.Exam(ctx, info.ExamID); err == nil {
		status.TerminalAllowed = exam.Document.Workspace.Terminal
	}
	return status, nil
}

// Supervise watches every workspace session until ctx ends: it takes the periodic snapshots, notices a lost agent and restarts the
// container, freezes a session whose time is up, and removes what has been frozen for the retention period.
func (m *Manager) Supervise(ctx context.Context) {
	ticker := time.NewTicker(m.opts.Tick)
	defer ticker.Stop()
	var refreshing atomic.Bool
	lastStats := time.Time{}
	for {
		m.SuperviseOnce(ctx)
		// What the containers use is asked of the runner every ten seconds, apart from the round, which it must not slow down.
		if time.Since(lastStats) >= 10*time.Second && refreshing.CompareAndSwap(false, true) {
			lastStats = time.Now()
			go func() {
				defer refreshing.Store(false)
				m.refreshStats(ctx)
				// What deleted exams left is removed as soon as it can be, and tried again until it is.
				m.CleanDeleted(ctx)
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// SuperviseOnce makes one round.
func (m *Manager) SuperviseOnce(ctx context.Context) {
	sessions, err := m.opts.Repo.Sessions(ctx)
	if err != nil {
		m.opts.Logger.Error("workspace: listing sessions", "error", err)
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, info := range sessions {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			m.superviseOne(ctx, info.SessionID)
		}()
	}
	wg.Wait()
}

func (m *Manager) superviseOne(ctx context.Context, session string) {
	defer m.lock(session)()
	// Read again under the lock: another goroutine may have changed it since the list was made.
	info, err := m.opts.Repo.Session(ctx, session)
	if err != nil {
		return
	}
	now := m.opts.Now()
	log := m.opts.Logger.With("session", session)
	switch info.State {
	case StateProvisioning:
		// A provisioning that nobody is finishing (the server restarted in the middle of it) is taken up again. One that is under way holds
		// the session's lock, so by the time this round has it, that one is done and the state is no longer provisioning.
		if info.Over(now) {
			m.settle(ctx, info, now)
			return
		}
		if _, err := m.provision(ctx, info); err != nil {
			log.Error("workspace: provisioning again failed", "error", err)
		}
	case StateFailed:
		// While there is time left the student's next connection tries again.
		if info.Over(now) {
			m.settle(ctx, info, now)
		}
	case StateReady:
		if info.Over(now) {
			m.freeze(ctx, info)
			return
		}
		m.watchReady(ctx, info)
	case StateFrozen:
		m.superviseFrozen(ctx, info, now)
	}
}

// superviseFrozen looks at a finished session (the caller holds the session's lock): after the retention period its container is
// removed; until then it is kept, retired.
func (m *Manager) superviseFrozen(ctx context.Context, info SessionInfo, now time.Time) {
	session, log := info.SessionID, m.opts.Logger.With("session", info.SessionID)
	if info.FrozenAt != nil && now.Sub(*info.FrozenAt) >= m.opts.Retention {
		if err := m.opts.Runner.Remove(ctx, session); err != nil {
			log.Error("workspace: removing the container after the retention period failed", "error", err)
			return
		}
		m.stopRecorder(session)
		m.setRetired(session, false)
		_ = m.opts.Repo.SetState(ctx, session, StateRemoved, "", now)
		log.Info("workspace removed after the retention period")
		return
	}
	// A session frozen by an earlier version of the server has its container paused, which still holds its memory.
	if m.isRetired(session) {
		return
	}
	switch _, err := m.opts.Runner.Retire(ctx, session); {
	case err == nil:
		m.setRetired(session, true)
	case !errors.Is(err, runner.ErrNotFound):
		log.Error("workspace: stopping the container of a finished session failed", "error", err)
	}
}

func (m *Manager) isRetired(session string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.retired[session]
}

func (m *Manager) setRetired(session string, retired bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if retired {
		m.retired[session] = true
	} else {
		delete(m.retired, session)
	}
}

// retire stops the container of a session that is over, so that it holds none of the runner's memory budget. A runner that has no such
// operation (one still running from before an upgrade) pauses it, as was done before.
func (m *Manager) retire(ctx context.Context, session string) error {
	_, err := m.opts.Runner.Retire(ctx, session)
	if err == nil {
		m.setRetired(session, true)
		return nil
	}
	if !errors.Is(err, runner.ErrNotFound) {
		return err
	}
	if _, err := m.opts.Runner.Pause(ctx, session); err != nil && !errors.Is(err, runner.ErrNotFound) {
		return err
	}
	return nil
}

// freeze ends a session's work: it takes the last snapshot and records the final submission made of it (so a student who never pressed
// Submit has one, and a student who did has the latest), then retires the container: its processes end, its files stay. It happens at
// the deadline plus grace, and when the student finished early or a proctor ended the session.
func (m *Manager) freeze(ctx context.Context, info SessionInfo) {
	log := m.opts.Logger.With("session", info.SessionID)
	submission, err := m.Submit(ctx, info.SessionID, SubmissionFinal)
	if err != nil {
		log.Error("workspace: the final submission failed; the container stays as it is and the next round tries again", "error", err)
		return
	}
	log.Info("workspace frozen", "snapshot", submission.SnapshotID, "submission", submission.ID, "files", submission.Files)
	// The transcripts end with the last of the output.
	m.stopRecorder(info.SessionID)
	// The student's connection is closed first, so that they are told the exam is over and not that their container was lost.
	m.closeRelay(info.SessionID, "the exam is over")
	if err := m.retire(ctx, info.SessionID); err != nil {
		log.Error("workspace: stopping the container failed", "error", err)
		return
	}
	_ = m.opts.Repo.SetState(ctx, info.SessionID, StateFrozen, "", m.opts.Now())
}

// watchReady looks at a running session: a container that is gone or stopped, or an agent that has gone quiet, is a lost agent; a
// healthy one gets its periodic snapshot.
func (m *Manager) watchReady(ctx context.Context, info SessionInfo) {
	log := m.opts.Logger.With("session", info.SessionID)
	status, err := m.opts.Runner.Status(ctx, info.SessionID)
	if err != nil {
		log.Warn("workspace: the runner did not answer", "error", err)
		return
	}
	switch status.State {
	case runner.StateMissing:
		m.stopRecorder(info.SessionID)
		_ = m.opts.Repo.SetState(ctx, info.SessionID, StateFailed, "the container is gone", m.opts.Now())
		log.Error("workspace: the container is gone")
		return
	case runner.StateExited, runner.StateCreated:
		if err := m.restart(ctx, info, "the container ended", false); err != nil {
			log.Error("workspace: the container could not be restarted", "error", err)
		}
		return
	case runner.StatePaused:
		// A container is paused only at the deadline; one that is paused before it is let go again.
		if _, err := m.opts.Runner.Unpause(ctx, info.SessionID); err != nil {
			log.Error("workspace: unpausing failed", "error", err)
		}
		return
	}
	m.startRecorder(info.SessionID)
	silent := !status.Agent.Connected || status.Agent.LastSeen.IsZero() || m.opts.Now().Sub(status.Agent.LastSeen) > m.opts.HeartbeatTimeout
	m.mu.Lock()
	if silent {
		m.silent[info.SessionID]++
	} else {
		delete(m.silent, info.SessionID)
	}
	rounds := m.silent[info.SessionID]
	m.mu.Unlock()
	if silent && rounds >= 3 {
		if err := m.restart(ctx, info, "the agent went quiet", true); err != nil {
			log.Error("workspace: the container could not be restarted", "error", err)
		}
		return
	}
	interval := m.opts.SnapshotEvery
	if exam, err := m.opts.Repo.Exam(ctx, info.ExamID); err == nil && exam.Document.Workspace.SnapshotSeconds != nil {
		interval = time.Duration(*exam.Document.Workspace.SnapshotSeconds) * time.Second
	}
	if info.LastSnapshotAt == nil || m.opts.Now().Sub(*info.LastSnapshotAt) >= interval {
		if _, _, err := m.Snapshots.Take(ctx, info.SessionID, ReasonPeriodic); err != nil {
			log.Error("workspace: the periodic snapshot failed", "error", err)
		}
	}
}

// restart is the answer to a lost agent (the caller holds the session's lock): a snapshot first, so that whatever happens next the student's files are kept, then the
// container is started again on the same volume, and the student's workspace is told.
func (m *Manager) restart(ctx context.Context, info SessionInfo, why string, stop bool) error {
	log := m.opts.Logger.With("session", info.SessionID)
	log.Warn("workspace: agent lost", "why", why)
	if _, _, err := m.Snapshots.Take(ctx, info.SessionID, ReasonAgentLoss); err != nil {
		log.Error("workspace: the snapshot at the loss of the agent failed", "error", err)
	}
	if stop {
		if _, err := m.opts.Runner.Stop(ctx, info.SessionID); err != nil {
			log.Error("workspace: stopping the container failed", "error", err)
		}
	}
	if _, err := m.opts.Runner.Start(ctx, info.SessionID); err != nil {
		return fmt.Errorf("restarting the container: %w", err)
	}
	if err := m.waitAgent(ctx, info.SessionID); err != nil {
		return fmt.Errorf("the agent did not come back: %w", err)
	}
	_ = m.opts.Repo.AddAgentRestart(ctx, info.SessionID)
	m.mu.Lock()
	delete(m.silent, info.SessionID)
	m.mu.Unlock()
	log.Info("workspace.agent_restarted")
	m.event(info.SessionID, EventAgentRestarted, nil)
	m.notifyRestart(info.SessionID)
	return nil
}
