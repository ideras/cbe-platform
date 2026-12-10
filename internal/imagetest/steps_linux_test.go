//go:build linux

package imagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"exam-platform/internal/agentproto"
	"exam-platform/internal/runner"
)

var errFaulty = errors.New("the runner failed")

// faulty is the fake runner with one of its calls failing (fail names it), a Ping that fails at first, or an image the runtime lost.
type faulty struct {
	fakeRunner
	fail    string
	pings   int
	missing bool
}

func (f *faulty) Ping(ctx context.Context) error {
	if f.fail == "ping" {
		return errFaulty
	}
	if f.pings > 0 {
		f.pings--
		return errFaulty
	}
	return nil
}

func (f *faulty) ImageInspect(ctx context.Context, name string) (runner.ImageStatus, error) {
	if f.fail == "inspect" {
		return runner.ImageStatus{}, errFaulty
	}
	status, err := f.fakeRunner.ImageInspect(ctx, name)
	if f.missing {
		status.Present = false
	}
	return status, err
}

func (f *faulty) Create(ctx context.Context, req runner.CreateRequest) (runner.Status, error) {
	if f.fail == "create" {
		f.Calls = append(f.Calls, "create "+req.Session)
		return runner.Status{}, errFaulty
	}
	return f.fakeRunner.Create(ctx, req)
}

func (f *faulty) Seed(ctx context.Context, session string, bundle io.Reader) (runner.Status, error) {
	if f.fail == "seed" {
		return runner.Status{}, errFaulty
	}
	return f.fakeRunner.Seed(ctx, session, bundle)
}

func (f *faulty) Start(ctx context.Context, session string) (runner.Status, error) {
	if f.fail == "start" {
		return runner.Status{}, errFaulty
	}
	return f.fakeRunner.Start(ctx, session)
}

func (f *faulty) Status(ctx context.Context, session string) (runner.Status, error) {
	if f.fail == "status" {
		return runner.Status{}, errFaulty
	}
	return f.fakeRunner.Status(ctx, session)
}

func (f *faulty) Remove(ctx context.Context, session string) error {
	if f.fail == "remove" {
		return errFaulty
	}
	return f.fakeRunner.Remove(ctx, session)
}

func (f *faulty) ConnectAgent(ctx context.Context, session string) (net.Conn, error) {
	if f.fail == "connect" {
		return nil, errFaulty
	}
	return f.fakeRunner.ConnectAgent(ctx, session)
}

// What stops the test is the error, in words that say which call of the runner it was; a workspace that was asked for is removed whatever
// happened after.
func TestWhatStopsTheTestIsSaidAndTheWorkspaceIsRemoved(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, test := range []struct {
		fail    string
		missing bool
		ctx     context.Context
		want    string
		asked   bool
	}{
		{"ping", false, canceled, "the runner does not answer: the runner failed", false},
		{"inspect", false, context.Background(), "the runner cannot say whether it has cbe/cpp20: the runner failed", false},
		{"", true, context.Background(), "the runner approves cbe/cpp20, and the container runtime does not have it: install it again with image install --replace", false},
		{"create", false, context.Background(), "the runner did not make the workspace: the runner failed", true},
		{"seed", false, context.Background(), "the runner did not put the starter in /work: the runner failed", true},
		{"start", false, context.Background(), "the runner did not start the workspace: the runner failed", true},
		{"connect", false, context.Background(), "the runner did not connect to the agent: the runner failed", true},
	} {
		r := &faulty{fakeRunner: newFake(t), fail: test.fail, missing: test.missing}
		var out bytes.Buffer
		_, err := run(test.ctx, Options{Image: "cbe/cpp20", Runner: r, Out: &out}, []string{groupStop})
		if err == nil || err.Error() != test.want {
			t.Errorf("%s: %v, want %q", test.fail, err, test.want)
		}
		created, removed := calls(r.fakeRunner, "create"), calls(r.fakeRunner, "remove")
		if !test.asked {
			if len(r.Calls) != 0 || out.Len() != 0 {
				t.Errorf("%s: a workspace was asked for: %v\n%s", test.fail, r.Calls, out.String())
			}
			continue
		}
		if len(created) != 1 || len(removed) != 1 || removed[0] != created[0] || !strings.HasSuffix(out.String(), "\nThe workspace "+created[0]+" was removed.\n") {
			t.Errorf("%s: the workspace was not removed: %v\n%s", test.fail, r.Calls, out.String())
		}
	}
}

// A runner that has just been restarted is waited for; an agent that does not come up is said; a workspace that cannot be removed is said.
func TestTheRunnerIsWaitedForAndWhatItCannotDoIsSaid(t *testing.T) {
	r := &faulty{fakeRunner: newFake(t), pings: 1}
	var out bytes.Buffer
	result, err := run(context.Background(), Options{Image: "cbe/cpp20", Runner: r, Out: &out}, []string{groupCourse})
	if err != nil || result.Passed != 0 || result.Failed != 0 || strings.Contains(out.String(), "==") || !strings.Contains(out.String(), "\n0 passed, 0 failed\n") {
		t.Errorf("a runner that answers the second time, and a group with no checks: %v %+v\n%s", err, result, out.String())
	}

	r = &faulty{fakeRunner: newFake(t), fail: "status"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := run(ctx, Options{Image: "cbe/cpp20", Runner: r}, []string{groupStop}); err == nil || err.Error() != "the agent of the workspace did not come up: the runner failed" {
		t.Errorf("an agent that does not come up: %v", err)
	}

	r = &faulty{fakeRunner: newFake(t), fail: "remove"}
	out.Reset()
	if _, err := run(context.Background(), Options{Image: "cbe/cpp20", Runner: r, Out: &out}, nil); err != nil {
		t.Fatal(err)
	}
	created := calls(r.fakeRunner, "create")
	if want := "\nwarning: the workspace " + created[0] + " could not be removed (the runner failed): the runner removes it when asked again (container.remove)\n"; !strings.HasSuffix(out.String(), want) {
		t.Errorf("a workspace that cannot be removed:\n%s", out.String())
	}
}

// agentOf is the agent of a workspace the fake runner made, as the test talks to it.
func agentOf(t *testing.T, ctx context.Context) *tester {
	t.Helper()
	r := newFake(t)
	session := "image-test-terminal"
	if _, err := r.Create(ctx, runner.CreateRequest{Session: session, Exam: Exam, Image: "cbe/cpp20", Resources: Resources}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Seed(ctx, session, starter()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(ctx, session); err != nil {
		t.Fatal(err)
	}
	if err := waitAgent(ctx, r, session); err != nil {
		t.Fatal(err)
	}
	conn, err := r.ConnectAgent(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	agent := &tester{ctx: ctx, o: Options{Runner: r}, session: session, c: agentproto.NewClient(conn)}
	t.Cleanup(func() { agent.c.Close() })
	return agent
}

// A command in a terminal: its status and what it printed (without the terminal's carriage returns); one that does not end in time says what
// it printed; an interrupted test, or an agent that is gone, ends the wait.
func TestATerminalCommandEndsOrIsGivenUpOn(t *testing.T) {
	agent := agentOf(t, context.Background())
	got, err := agent.run("printf 'a\\nb\\n'; exit 3", 80, 24, 20*time.Second)
	if err != nil || got.code != 3 || got.output != "a\nb\n" || got.oomKilled {
		t.Errorf("a command that ends: %+v %v", got, err)
	}
	if _, err := agent.run("echo started; sleep 10", 80, 24, time.Second); err == nil || !strings.HasPrefix(err.Error(), "it did not end within 1s; it printed:\n") || !strings.Contains(err.Error(), "started") {
		t.Errorf("a command that does not end: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	agent = agentOf(t, ctx)
	time.AfterFunc(500*time.Millisecond, cancel)
	if _, err := agent.run("sleep 10", 80, 24, 20*time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("an interrupted test: %v", err)
	}

	agent = agentOf(t, context.Background())
	time.AfterFunc(500*time.Millisecond, func() { agent.c.Close() })
	if _, err := agent.run("sleep 10", 80, 24, 20*time.Second); !errors.Is(err, agentproto.ErrClosed) {
		t.Errorf("an agent that is gone: %v", err)
	}
}
