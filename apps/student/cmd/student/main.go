package main

import (
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	student "exam-platform/apps/student"
	"exam-platform/apps/student/internal/client"
	"exam-platform/apps/student/internal/remotewatch"
	"exam-platform/apps/student/internal/sessionwatch"
	"exam-platform/apps/student/internal/spike"
	"exam-platform/apps/student/internal/sysvolume"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// appName is the application's name: Wails names the macOS menu's items after it.
const appName = "cbe-portal-student"

// version is the release, set by the build: go build -ldflags "-X main.version=v0.15.0".
var version = "dev"

func main() {
	defaults := client.DefaultOptions()
	f := parseFlags(defaults)
	if f.showVersion {
		fmt.Println("cbe-portal-student", version)
		return
	}
	if f.worker {
		runCaptureWorker(f.capture)
		return
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	n := &native{}
	nativeCapture := spike.New()
	examClient, err := client.New(n.clientOptions(defaults, f, logger, nativeCapture))
	if err != nil {
		logger.Error("student configuration invalid", "error", err)
		os.Exit(1)
	}
	n.exam = examClient
	defer examClient.ServiceShutdown()
	watching, stopWatching := context.WithCancel(context.Background())
	defer stopWatching()
	watchSession(watching, examClient)
	app := n.open(nativeCapture, f.deterrence)
	if err := app.Run(); err != nil {
		logger.Error("student application failed", "error", err)
		os.Exit(1)
	}
}

// flags is the application's command line.
type flags struct {
	showVersion, deterrence, capture, worker bool
	server                                   string
	debounce, periodic, poll                 time.Duration
}

// parseFlags reads the command line, whose settings default to the client's defaults.
func parseFlags(defaults client.Options) flags {
	var f flags
	flag.BoolVar(&f.showVersion, "version", false, "print the version and exit")
	flag.BoolVar(&f.deterrence, "deterrence-spike", false, "test fullscreen and always-on-top; not a security boundary")
	flag.BoolVar(&f.capture, "capture-spike", false, "compatibility option; manual capture controls are available by default")
	flag.BoolVar(&f.worker, "capture-spike-worker", false, "internal one-shot PNG capture worker")
	flag.StringVar(&f.server, "server", defaults.Server, "instructor's server address (http:// on the exam LAN, https:// over the internet)")
	flag.DurationVar(&f.debounce, "autosave-debounce", defaults.Debounce, "edit debounce before a full-snapshot save")
	flag.DurationVar(&f.periodic, "autosave-interval", defaults.Periodic, "periodic save backstop during continuous edits")
	flag.DurationVar(&f.poll, "status-interval", defaults.Poll, "server status polling cadence")
	flag.Parse()
	return f
}

// runCaptureWorker is the internal one-shot capture worker: it writes a PNG of the desktop to standard output.
func runCaptureWorker(capture bool) {
	if !capture {
		fmt.Fprintln(os.Stderr, "capture worker requires --capture-spike")
		os.Exit(2)
	}
	if err := spike.CaptureDesktopPNG(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// native is what the client's callbacks act on: the window and the application, which are made after the client, the client
// itself, and whether the application is closing.
type native struct {
	window  *application.WebviewWindow
	app     *application.App
	exam    *client.Service
	closing atomic.Bool
}

// clientOptions are the client's options: defaults with the command line's settings, the system's sound, and the callbacks to
// the window, the screen capture and the page.
func (n *native) clientOptions(options client.Options, f flags, logger *slog.Logger, nativeCapture *spike.ShellService) client.Options {
	options.Server, options.Debounce, options.Periodic, options.Poll = f.server, f.debounce, f.periodic, f.poll
	options.Version = version
	options.Sound.Control = sysvolume.System{}
	if runtime.GOOS == "linux" {
		// Only Linux (PulseAudio/PipeWire) tells the application at once that the volume changed; Windows and macOS keep to
		// the heartbeat and periodic checks.
		options.Sound.Watch = sysvolume.System{}.Watch
	}
	options.Sound.OnError = func(operation string, err error) { logger.Warn("system sound", "operation", operation, "error", err) }
	options.OnCompletion = n.completed
	options.OnClose = func() { n.closing.Store(true); n.window.Close() }
	options.Monitoring.OnWindowRelaxed = n.relaxWindow
	options.Monitoring.OnParticipation = n.participate
	screenshotAdapters(&options, nativeCapture)
	options.Monitoring.OnAlert = func(incident client.Incident) { n.app.Event.Emit("exam:unfocus-alert", incident) }
	options.Monitoring.OnIncident = func(incident client.Incident) { n.app.Event.Emit("exam:unfocus-hook", incident) }
	// A workspace exam's terminal output and the server's messages reach the page as events; the page never has a connection of its own.
	options.Workspace.OnOutput = func(term uint32, data []byte) {
		n.app.Event.Emit("workspace:output", map[string]any{"term": term, "data": base64.StdEncoding.EncodeToString(data)})
	}
	options.Workspace.OnMessage = func(message string) { n.app.Event.Emit("workspace:message", message) }
	return options
}

// completed gives the student the computer back once the exam is complete: the window is no longer full screen or on top.
func (n *native) completed() {
	application.InvokeSync(func() {
		if !n.closing.Load() {
			n.window.SetAlwaysOnTop(false)
			n.window.UnFullscreen()
		}
	})
}

// relaxWindow makes the window an ordinary one while the student reconnects after asking for it: full screen and on top of
// everything else it hides the computer's network settings, and the student could not change network. It is full screen
// again when the instructor unlocks the exam, and takes the focus so that the student does not have to find it.
func (n *native) relaxWindow(relaxed bool) {
	// Each of these window calls already runs on the main thread by itself, as OnParticipation's do: wrapping them all in
	// one InvokeSync would only hold this goroutine, which also drives the alarm and the screenshots, for the whole sequence.
	if n.closing.Load() {
		return
	}
	if relaxed {
		n.window.SetAlwaysOnTop(false)
		n.window.UnFullscreen()
		return
	}
	n.window.Fullscreen()
	n.window.SetAlwaysOnTop(true)
	n.window.Focus()
	// Some window managers drop a request for focus made while the window is still changing state, and some never grant
	// it to a window the student did not click: ask again once it has settled. The window shows a note to click it when
	// it is still not the active one.
	time.AfterFunc(500*time.Millisecond, func() {
		if !n.closing.Load() {
			n.window.Focus()
		}
	})
}

// participate makes the window full screen and on top once the student is in the exam.
func (n *native) participate() {
	// Fullscreen/topmost are bypassable deterrents, not a security boundary.
	n.window.Fullscreen()
	n.window.SetAlwaysOnTop(true)
	client.ObserveNativeFocus(n.exam, n.window.IsFocused)
}

// screenshotAdapters connect the client's screen capture to the system's.
func screenshotAdapters(options *client.Options, nativeCapture *spike.ShellService) {
	options.Screenshots.Test = func(ctx context.Context) (client.CaptureTestResult, error) {
		result, err := nativeCapture.TestScreenshot(ctx)
		return client.CaptureTestResult{Width: result.Width, Height: result.Height}, err
	}
	options.Screenshots.Capture = spike.CaptureExamPNG
	options.Screenshots.Permission = func(request bool) client.CapturePermission {
		var result spike.CapturePermission
		if request {
			application.InvokeSync(func() { result = spike.CheckCapturePermission(true) })
		} else {
			result = spike.CheckCapturePermission(false)
		}
		return client.CapturePermission{Supported: result.Supported, Granted: result.Granted, TestRequired: result.TestRequired, Message: result.Message}
	}
}

// watchSession tells the client what happens to the student's session until ctx ends. A student who switches to a text
// console (Ctrl+Alt+F3) or to another user leaves the exam without the window losing its focus: the session being off screen
// counts as leaving the window. A Remote Desktop session, or remote-control software that the server named at the login, is
// told to the instructor.
func watchSession(ctx context.Context, exam *client.Service) {
	go sessionwatch.Watch(ctx, func(active bool, reason sessionwatch.Reason) {
		client.ReportSessionActive(exam, active, string(reason))
	})
	go remotewatch.Watch(ctx, func() []string { return client.RemoteTools(exam) }, func(found []remotewatch.Finding) {
		findings := make([]client.RemoteFinding, len(found))
		for i, finding := range found {
			// The two types have the same fields: a field added to one and not the other stops this from compiling, where a copy
			// field by field would drop it without a word.
			findings[i] = client.RemoteFinding(finding)
		}
		client.ReportRemote(exam, findings)
	})
}

// open makes the application and its window, and has the window's focus and closing told to the client.
func (n *native) open(nativeCapture *spike.ShellService, deterrence bool) *application.App {
	app := application.New(application.Options{
		Name: appName, Description: "CBE Portal student application",
		Services: []application.Service{application.NewService(n.exam), application.NewService(nativeCapture)},
		Assets:   application.AssetOptions{Handler: application.AssetFileServerFS(student.Assets)},
		Mac:      application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	n.app = app
	if runtime.GOOS == "darwin" {
		// The exam's own menu bar, without the keys of Wails's default one that close, reload or zoom the window (menu.go).
		app.Menu.SetApplicationMenu(examMenu(appName))
	}
	options := application.WebviewWindowOptions{Title: "CBE Portal", Width: 1000, Height: 700, URL: "/"}
	if deterrence {
		// Native window constraints are bypassable deterrents, not a security boundary.
		options.AlwaysOnTop = true
		options.StartState = application.WindowStateFullscreen
	}
	window := app.Window.NewWithOptions(options)
	n.window = window
	reportFocus := func(*application.WindowEvent) { client.ObserveNativeFocus(n.exam, window.IsFocused) }
	window.OnWindowEvent(events.Common.WindowFocus, reportFocus)
	window.OnWindowEvent(events.Common.WindowLostFocus, reportFocus)
	window.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) { n.closing.Store(true); client.CloseMonitoring(n.exam) })
	app.OnShutdown(func() { n.closing.Store(true); client.CloseMonitoring(n.exam) })
	return app
}
