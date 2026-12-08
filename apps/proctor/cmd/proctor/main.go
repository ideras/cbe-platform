package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"

	proctor "exam-platform/apps/proctor"
	"exam-platform/apps/proctor/internal/dashboard"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// version is the release, set by the build: go build -ldflags "-X main.version=v0.15.0".
var version = "dev"

func main() {
	opts := dashboard.DefaultOptions()
	opts.Version = version
	f := parseFlags(opts.Server)
	if f.showVersion {
		fmt.Println("cbe-portal-proctor", version)
		return
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := f.apply(&opts); err != nil {
		logger.Error("invalid proctor credential file")
		os.Exit(1)
	}
	n := &native{}
	n.callbacks(&opts)
	service, err := dashboard.New(opts)
	if err != nil {
		logger.Error("invalid proctor configuration", "error", err)
		os.Exit(1)
	}
	defer service.ServiceShutdown()
	n.open(service)
	if err := n.app.Run(); err != nil {
		logger.Error("proctor application failed")
		os.Exit(1)
	}
}

// flags is the dashboard's command line.
type flags struct {
	server, examID, tokenFile, configFile string
	// serverSet says the server address was typed on purpose: only such an address is connected to at startup.
	serverSet   bool
	showVersion bool
}

// parseFlags reads the command line; the server address defaults to defaultServer.
func parseFlags(defaultServer string) flags {
	server := flag.String("server", defaultServer, "server address (http:// on the exam LAN, https:// over the internet)")
	exam := flag.String("exam-id", "", "exam UUID to monitor after connecting; default is the published exam. Selection does not change student admission")
	tokenFile := flag.String("admin-token-file", "", "private credential file; never pass the token itself as an argument")
	showVersion := flag.Bool("version", false, "print the version and exit")
	configFile := flag.String("config", "", "settings file where the dashboard remembers the server address and the last token file; default is cbe-portal-proctor/config.json in the user's configuration folder")
	flag.Parse()
	f := flags{server: *server, examID: *exam, tokenFile: *tokenFile, configFile: *configFile, showVersion: *showVersion}
	flag.Visit(func(set *flag.Flag) { f.serverSet = f.serverSet || set.Name == "server" })
	return f
}

// apply puts the command line's settings into the dashboard's options. It fails only when the token file cannot be read.
func (f flags) apply(opts *dashboard.Options) error {
	opts.Server, opts.ExamID = f.server, f.examID
	opts.ServerSet = opts.ServerSet || f.serverSet
	if f.tokenFile != "" {
		token, err := dashboard.ReadCredential(f.tokenFile)
		if err != nil {
			return err
		}
		opts.Token = token
		if opts.TokenFile, err = filepath.Abs(f.tokenFile); err != nil {
			opts.TokenFile = ""
		}
	}
	configFile := f.configFile
	if configFile == "" {
		if path, err := dashboard.DefaultConfigPath(); err == nil {
			configFile = path
		}
	}
	if configFile != "" {
		if path, err := filepath.Abs(configFile); err == nil {
			opts.ConfigFile = path
		}
	}
	return nil
}

// native is what the dashboard's callbacks act on: the application and its main window, which are made after the dashboard,
// and whether the operator has confirmed closing.
type native struct {
	app    *application.App
	window *application.WebviewWindow
	// quitting is set once the operator has confirmed closing; until then closing the main window only asks them.
	quitting atomic.Bool
}

// callbacks connect the dashboard's file dialogs, windows and closing to the application's. The dialogs run on the
// application's own UI thread; the application exists before any window can ask for a file.
func (n *native) callbacks(opts *dashboard.Options) {
	opts.Quit = func() { n.quitting.Store(true); n.app.Quit() }
	opts.Choose = n.chooseFile
	opts.OpenWindow = n.openWindow
	opts.Save = func(request dashboard.SaveDialog) (string, error) {
		return n.app.Dialog.SaveFile().SetFilename(request.Filename).AddFilter(request.FilterName, request.Pattern).PromptForSingleSelection()
	}
	opts.ChooseFolder = n.chooseFolder
	// Giving a folder to the browser opens it in the system's file manager and returns at once.
	opts.OpenFolder = func(path string) error { return n.app.Browser.OpenFile(path) }
}

// chooseFile asks for one file, in front of the main window.
func (n *native) chooseFile(request dashboard.FileDialog) (string, error) {
	dialog := n.app.Dialog.OpenFile().AttachToWindow(n.window).SetTitle(request.Title).CanChooseFiles(true).CanChooseDirectories(false)
	if request.Pattern != "" { // the token file has no extension to filter on
		dialog = dialog.AddFilter(request.FilterName, request.Pattern)
	}
	if request.Directory != "" {
		dialog = dialog.SetDirectory(request.Directory)
	}
	return dialog.PromptForSingleSelection()
}

// chooseFolder asks for one folder, which the operator may create in the dialog.
func (n *native) chooseFolder(request dashboard.FolderDialog) (string, error) {
	dialog := n.app.Dialog.OpenFile().SetTitle(request.Title).CanChooseFiles(false).CanChooseDirectories(true).CanCreateDirectories(true)
	if request.Directory != "" {
		dialog = dialog.SetDirectory(request.Directory)
	}
	return dialog.PromptForSingleSelection()
}

// openWindow shows a page in the window of its name, bringing that window forward when it is already open.
func (n *native) openWindow(request dashboard.WindowRequest) error {
	if window, ok := n.app.Window.GetByName(request.Name); ok {
		window.SetTitle(request.Title)
		window.SetURL(request.URL)
		window.Restore()
		window.Show()
		window.Focus()
		return nil
	}
	n.app.Window.NewWithOptions(application.WebviewWindowOptions{Name: request.Name, Title: request.Title, Width: request.Width, Height: request.Height, URL: request.URL})
	return nil
}

// open makes the application and its main window. The monitoring, review and image windows belong to the main one: closing it
// closes the dashboard, so it asks first. The page shows the confirmation and calls Quit when the operator agrees.
func (n *native) open(service *dashboard.Service) {
	n.app = application.New(application.Options{Name: "cbe-portal-proctor", Description: "CBE Portal proctor: exam monitoring and review", Services: []application.Service{application.NewService(service)}, Assets: application.AssetOptions{Handler: application.AssetFileServerFS(proctor.Assets)}, Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true}})
	n.window = n.app.Window.NewWithOptions(application.WebviewWindowOptions{Name: "main", Title: "CBE Portal Proctor", Width: 1280, Height: 850, URL: "/"})
	n.window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !n.quitting.Load() {
			event.Cancel()
			n.app.Event.Emit("dashboard:close-requested")
		}
	})
}
