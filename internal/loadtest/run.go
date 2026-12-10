package loadtest

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Config is what a load test is.
type Config struct {
	// Server is the exam server's address (http://host:port); PIN is the exam's; Accounts are the students, one simulated student each.
	Server   string
	PIN      string
	Accounts []string
	// Duration is how long the steady state lasts, once every workspace is up. Ramp is how long the logins are spread over (a class does
	// not log in in the same second); ReadyWait is how long to wait for every workspace to come up.
	Duration, Ramp, ReadyWait time.Duration
	// Storms are the moments (from the start of the steady state) at which every student has the build of the whole project run at once: the
	// teacher who says "now run make".
	Storms []time.Duration
	// ThinkMin and ThinkMax bound the pause between two stretches of work; SaveGap is the time between the autosaves of one stretch;
	// Heartbeat is how often the application tells the server it is there.
	ThinkMin, ThinkMax, SaveGap, Heartbeat time.Duration
	Seed                                   int64
	// Poll are what the proctor's application reads over and over while the class works (the roster and the sessions): each is asked for every
	// Every with the admin token, and its time is a measurement of its own ("proctor: " and the name).
	Poll []Poll
	// Sample, when set, is called every SampleEvery for what the machine is doing (the host's numbers); the values go to the time series.
	Sample      func() map[string]float64
	SampleEvery time.Duration
	// Logf, when set, is told how the test goes.
	Logf func(format string, args ...any)
	HTTP *http.Client
}

func (c *Config) defaults() {
	if c.Duration <= 0 {
		c.Duration = 30 * time.Minute
	}
	if c.Ramp <= 0 {
		c.Ramp = 20 * time.Second
	}
	if c.ReadyWait <= 0 {
		c.ReadyWait = 5 * time.Minute
	}
	if c.ThinkMin <= 0 {
		c.ThinkMin, c.ThinkMax = 4*time.Second, 14*time.Second
	}
	if c.SaveGap <= 0 {
		c.SaveGap = time.Second
	}
	if c.Heartbeat <= 0 {
		c.Heartbeat = 5 * time.Second
	}
	if c.SampleEvery <= 0 {
		c.SampleEvery = 10 * time.Second
	}
	if c.Logf == nil {
		c.Logf = func(string, ...any) {}
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 4}}
	}
}

// Point is one reading of the machine, a time from the start of the steady state (negative while the class was still logging in).
type Point struct {
	At     time.Duration
	Values map[string]float64
}

// Result is what a load test measured.
type Result struct {
	Students int
	Ready    int
	Started  time.Time
	Steady   time.Duration
	Summary  Summary
	Series   []Point
}

// Run makes the class take the exam. It returns when every student has submitted and left, or when ctx ends.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	cfg.defaults()
	if len(cfg.Accounts) == 0 {
		return nil, fmt.Errorf("no students")
	}
	r := newClassRun(&cfg)
	working, endWork := context.WithCancel(ctx)
	defer endWork()
	finishing, endFinish := context.WithCancel(ctx)
	defer endFinish()
	r.working, r.finishing = working, finishing
	go r.sample()
	for i, account := range cfg.Accounts {
		r.ready.Add(1)
		r.done.Add(1)
		s := newStudent(&cfg, r.rec, account, cfg.Seed+int64(i)*7919)
		login := time.Duration(float64(cfg.Ramp) * float64(i) / float64(len(cfg.Accounts)))
		go r.take(ctx, s, login)
	}
	r.waitReady(ctx)
	steady := r.steadyState(ctx)
	endWork()
	r.finish(endFinish)
	return r.results(steady), nil
}

// classRun is a load test as it goes: the class, the moments the students wait for, and the machine's readings.
type classRun struct {
	cfg    *Config
	rec    *Recorder
	result *Result
	start  chan struct{}   // closed when the steady state starts
	storms []chan struct{} // each closed at its moment

	ready, done sync.WaitGroup
	countMu     sync.Mutex
	readyCount  int
	// working ends with the steady state; finishing, when the students who have not submitted are given up on.
	working, finishing context.Context

	seriesMu                 sync.Mutex
	readings                 []reading
	samplerStop, samplerDone chan struct{}
}

// reading is one reading of the machine, at the time it was taken.
type reading struct {
	at     time.Time
	values map[string]float64
}

func newClassRun(cfg *Config) *classRun {
	r := &classRun{cfg: cfg, rec: NewRecorder(), result: &Result{Students: len(cfg.Accounts), Started: time.Now()}, start: make(chan struct{}),
		storms: make([]chan struct{}, len(cfg.Storms)), samplerStop: make(chan struct{}), samplerDone: make(chan struct{})}
	for i := range r.storms {
		r.storms[i] = make(chan struct{})
	}
	return r
}

// sample reads the machine from the first login on, until the students are done (the times are made relative to the steady state's start
// at the end).
func (r *classRun) sample() {
	defer close(r.samplerDone)
	if r.cfg.Sample == nil {
		return
	}
	ticker := time.NewTicker(r.cfg.SampleEvery)
	defer ticker.Stop()
	for {
		values := r.cfg.Sample()
		r.seriesMu.Lock()
		r.readings = append(r.readings, reading{at: time.Now(), values: values})
		r.seriesMu.Unlock()
		select {
		case <-ticker.C:
		case <-r.samplerStop:
			return
		}
	}
}

// take is one student's exam: logging in after a while, getting the workspace up, working until the steady state ends, and submitting.
func (r *classRun) take(ctx context.Context, s *student, login time.Duration) {
	defer r.done.Done()
	counted := false
	defer r.markReady(&counted, false)
	if !s.sleep(ctx, login) {
		return
	}
	if err := s.login(ctx); err != nil {
		r.cfg.Logf("%s: %v", s.account, err)
		return
	}
	heartbeats, endHeartbeats := context.WithCancel(ctx)
	defer endHeartbeats()
	go s.heartbeats(heartbeats)
	if err := s.dial(ctx); err != nil {
		r.rec.Add("connect", 0, failure(err))
		r.cfg.Logf("%s: %v", s.account, err)
		return
	}
	defer s.close()
	if !r.prepared(ctx, s) {
		return
	}
	r.markReady(&counted, true)
	select {
	case <-r.start:
	case <-ctx.Done():
		return
	}
	if !r.work(s) {
		return
	}
	// The end of the exam: everyone submits, which takes a snapshot of /work for each of them.
	if _, err := s.timed(r.finishing, OpSubmit, "submit", nil); err != nil {
		r.cfg.Logf("%s: submit: %v", s.account, err)
	}
}

// markReady counts a student as ready (ok) or as one who will not be, once: the first call for a student is the one that counts.
func (r *classRun) markReady(counted *bool, ok bool) {
	if *counted {
		return
	}
	*counted = true
	if ok {
		r.countMu.Lock()
		r.readyCount++
		r.countMu.Unlock()
	}
	r.ready.Done()
}

// prepared waits for a student's workspace to be up and finds what is in it. It says whether the student is ready to work.
func (r *classRun) prepared(ctx context.Context, s *student) bool {
	if err := s.ready(ctx, r.cfg.ReadyWait); err != nil {
		r.cfg.Logf("%s: %v", s.account, err)
		return false
	}
	if err := s.discover(ctx); err != nil {
		r.cfg.Logf("%s: %v", s.account, err)
		return false
	}
	return true
}

// work is a student's steady state: stretches of work with pauses between them, and each storm as it comes. It says whether the student
// is still there at the end (not when the connection ended and could not be made again).
func (r *classRun) work(s *student) bool {
	go s.typist(r.working, s.rnd.Int63())
	next := 0
	for r.working.Err() == nil {
		if !r.connected(s) {
			r.rec.Event("student lost for good")
			return false
		}
		// A storm everyone answers at once, otherwise a stretch of work.
		if r.storm(s, &next) {
			continue
		}
		if err := s.cycle(r.working); err != nil && r.working.Err() == nil {
			r.rec.Event("a stretch of work failed: " + failure(err))
		}
		r.pause(s, next)
	}
	return true
}

// connected makes a student's connection again when it has ended. It says whether the student has one.
func (r *classRun) connected(s *student) bool {
	_, closed := s.connection()
	if closed == nil {
		return true
	}
	select {
	case <-closed:
		return s.reconnect(r.working)
	default:
		return true
	}
}

// storm has a student build the whole project when the next storm has come. It says whether it had.
func (r *classRun) storm(s *student, next *int) bool {
	if *next >= len(r.storms) {
		return false
	}
	select {
	case <-r.storms[*next]:
		*next++
		if err := s.touchEverything(r.working); err == nil {
			_ = s.make(r.working, OpStorm, "make")
		}
		return true
	default:
		return false
	}
}

// pause is a student's pause between two stretches of work, which the next storm or the end of the steady state cuts short.
func (r *classRun) pause(s *student, next int) {
	wait := time.NewTimer(s.between(r.cfg.ThinkMin, r.cfg.ThinkMax))
	if next < len(r.storms) {
		select {
		case <-wait.C:
		case <-r.storms[next]:
			wait.Stop()
		case <-r.working.Done():
		}
	} else {
		select {
		case <-wait.C:
		case <-r.working.Done():
		}
	}
}

// waitReady waits for every student to be ready to work, or for as long as that may take, and counts those who are.
func (r *classRun) waitReady(ctx context.Context) {
	r.cfg.Logf("%d students are logging in over %v", len(r.cfg.Accounts), r.cfg.Ramp)
	readyDone := make(chan struct{})
	go func() { r.ready.Wait(); close(readyDone) }()
	select {
	case <-readyDone:
	case <-time.After(r.cfg.Ramp + r.cfg.ReadyWait + time.Minute):
		r.cfg.Logf("not every student is ready: going on with those who are")
	case <-ctx.Done():
	}
	r.countMu.Lock()
	r.result.Ready = r.readyCount
	r.countMu.Unlock()
	r.cfg.Logf("%d of %d students are working; the steady state starts", r.result.Ready, r.result.Students)
}

// steadyState lets the students work for the test's duration, with the proctor's polls and the storms at their moments. It returns when
// the steady state started.
func (r *classRun) steadyState(ctx context.Context) time.Time {
	r.rec.Reset()
	steady := time.Now()
	close(r.start)
	for _, poll := range r.cfg.Poll {
		go poller(r.working, r.rec, r.cfg.HTTP, r.cfg.Server, poll)
	}
	timers := []*time.Timer{}
	for i, at := range r.cfg.Storms {
		i := i
		timers = append(timers, time.AfterFunc(at, func() {
			r.cfg.Logf("storm %d: every student builds the whole project now", i+1)
			close(r.storms[i])
		}))
	}
	select {
	case <-time.After(r.cfg.Duration):
	case <-ctx.Done():
	}
	for _, timer := range timers {
		timer.Stop()
	}
	r.result.Steady = time.Since(steady)
	r.cfg.Logf("the steady state is over after %v: the students submit", r.result.Steady.Round(time.Second))
	return steady
}

// finish waits for the students to submit and leave, for 5 minutes at most (then it gives up on them), and stops reading the machine.
func (r *classRun) finish(giveUp context.CancelFunc) {
	finished := make(chan struct{})
	go func() { r.done.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(5 * time.Minute):
		r.cfg.Logf("some students did not finish in 5 minutes")
		giveUp()
	}
	close(r.samplerStop)
	<-r.samplerDone
}

// results are what the test measured, the machine's readings in time order from the steady state's start.
func (r *classRun) results(steady time.Time) *Result {
	r.result.Summary = r.rec.Summary()
	r.seriesMu.Lock()
	for _, reading := range r.readings {
		r.result.Series = append(r.result.Series, Point{At: reading.at.Sub(steady), Values: reading.values})
	}
	r.seriesMu.Unlock()
	sort.Slice(r.result.Series, func(i, j int) bool { return r.result.Series[i].At < r.result.Series[j].At })
	return r.result
}

// WriteSeries writes the machine's readings as CSV: one line for each, with a column for each thing read.
func (r *Result) WriteSeries(w *csv.Writer) error {
	names := map[string]bool{}
	for _, point := range r.Series {
		for name := range point.Values {
			names[name] = true
		}
	}
	var columns []string
	for name := range names {
		columns = append(columns, name)
	}
	sort.Strings(columns)
	if err := w.Write(append([]string{"seconds_from_steady_state"}, columns...)); err != nil {
		return err
	}
	for _, point := range r.Series {
		row := []string{strconv.FormatFloat(point.At.Seconds(), 'f', 1, 64)}
		for _, name := range columns {
			if value, ok := point.Values[name]; ok {
				row = append(row, strconv.FormatFloat(value, 'f', 3, 64))
			} else {
				row = append(row, "")
			}
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

// Poll is something the proctor's application asks the server for every few seconds.
type Poll struct {
	Name  string
	Path  string
	Token string
	Every time.Duration
}

// poller asks for a page until ctx ends, and records how long each answer took.
func poller(ctx context.Context, rec *Recorder, client *http.Client, server string, poll Poll) {
	ticker := time.NewTicker(poll.Every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		begin := time.Now()
		req, err := http.NewRequestWithContext(ctx, "GET", server+poll.Path, nil)
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+poll.Token)
		response, err := client.Do(req)
		problem := ""
		if err != nil {
			problem = failure(err)
		} else {
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				problem = fmt.Sprintf("status %d", response.StatusCode)
			}
		}
		if ctx.Err() == nil {
			rec.Add("proctor: "+poll.Name, time.Since(begin), problem)
		}
	}
}

// Column is what the machine's readings of one thing came to during the steady state.
type Column struct {
	Name string
	Mean float64
	P95  float64
	Max  float64
	N    int
}

// Machine summarizes the readings taken during the steady state, one column for each thing read, by name.
func (r *Result) Machine() []Column {
	values := map[string][]float64{}
	for _, point := range r.Series {
		if point.At < 0 {
			continue
		}
		for name, value := range point.Values {
			values[name] = append(values[name], value)
		}
	}
	var names []string
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	columns := make([]Column, 0, len(names))
	for _, name := range names {
		series := values[name]
		sort.Float64s(series)
		var total float64
		for _, value := range series {
			total += value
		}
		rank := int(float64(len(series))*0.95+0.999999) - 1
		columns = append(columns, Column{Name: name, N: len(series), Mean: total / float64(len(series)), P95: series[max(0, min(rank, len(series)-1))], Max: series[len(series)-1]})
	}
	return columns
}

// MachineMarkdown writes the machine's table.
func (r *Result) MachineMarkdown(w io.Writer) {
	fmt.Fprintln(w, "| Reading | mean | 95th percentile | max | readings |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|")
	for _, column := range r.Machine() {
		fmt.Fprintf(w, "| %s | %.1f | %.1f | %.1f | %d |\n", column.Name, column.Mean, column.P95, column.Max, column.N)
	}
}
