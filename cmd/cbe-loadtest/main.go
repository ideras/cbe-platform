// Command cbe-loadtest makes a class of simulated students take a workspace exam on a running exam server, and reports how long everything took.
// It is the Phase 8 load test (docs/workspace/load-test.md): run it on the machine of the exam server, or on another one, so that the router is
// between the students and the server.
//
//	cbe-loadtest -server http://192.168.1.10:8080 -admin-token-file token -package pkg -students 40 -duration 30m -out results   (makes the class and the exam)
//	cbe-loadtest -server http://192.168.1.10:8080 -pin SECRET -students 40 -duration 30m -out results                          (an exam that is already there)
//
// The exam is the project of testdata/workspace/lab-carga, compiled by examc: `build/examc -json -bundles pkg testdata/workspace/lab-carga > pkg/document.json`.
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"exam-platform/internal/loadtest"
)

func main() {
	o := parseOptions()
	if o.server == "" {
		fail(2, "-server is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	accounts := loadtest.Accounts(o.prefix, o.students)
	if o.tokenFile != "" {
		makeExam(ctx, &o, accounts)
	}
	if o.pin == "" {
		fail(2, "-pin is required for an exam that is already there")
	}
	result, err := loadtest.Run(ctx, config(o, accounts))
	if err != nil {
		fail(1, err)
	}
	if err := writeResults(o.out, result); err != nil {
		fail(1, err)
	}
	report(result, o.out)
}

// options are what the command line says.
type options struct {
	server, pin, prefix, storms, out, tokenFile, packageDir string
	students                                                int
	duration, ramp                                          time.Duration
	seed                                                    int64
}

func parseOptions() options {
	var o options
	flag.StringVar(&o.server, "server", "", "the exam server's address, http://host:port (required)")
	flag.StringVar(&o.pin, "pin", "", "the exam's PIN (with -admin-token-file and -package, the one the exam is made with; default: a random one)")
	flag.IntVar(&o.students, "students", 40, "how many students")
	flag.StringVar(&o.prefix, "accounts-prefix", "LT", "the account numbers are this and 001, 002, ...")
	flag.DurationVar(&o.duration, "duration", 30*time.Minute, "how long the students work once every workspace is up")
	flag.DurationVar(&o.ramp, "ramp", 30*time.Second, "how long the logins are spread over")
	flag.StringVar(&o.storms, "storms", "", "moments (from the start of the work, 10m,20m) at which every student builds the whole project at once; default: the middle")
	flag.StringVar(&o.out, "out", "load-test-results", "the folder for the results")
	flag.StringVar(&o.tokenFile, "admin-token-file", "", "the admin token's file: with it the class and the exam are made and published first")
	flag.StringVar(&o.packageDir, "package", "", "the folder examc compiled the load test's package into (document.json, starter.tar)")
	flag.Int64Var(&o.seed, "seed", time.Now().UnixNano(), "the seed of the students' choices")
	flag.Parse()
	return o
}

// fail says what went wrong and ends the command with this code.
func fail(code int, args ...any) {
	fmt.Fprintln(os.Stderr, append([]any{"cbe-loadtest:"}, args...)...)
	os.Exit(code)
}

// makeExam makes the class and the exam with the admin token, and says the exam's PIN, made up when the command line gives none.
func makeExam(ctx context.Context, o *options, accounts []string) {
	token, err := os.ReadFile(o.tokenFile)
	if err != nil || o.packageDir == "" {
		fail(2, "-admin-token-file needs a readable file and -package")
	}
	if o.pin == "" {
		o.pin = fmt.Sprintf("load-%d", time.Now().Unix())
	}
	examID, err := loadtest.Setup(ctx, o.server, strings.TrimSpace(string(token)), o.packageDir, fmt.Sprintf("Load test %s", time.Now().Format("2006-01-02 15:04")), o.pin, accounts, o.duration+30*time.Minute)
	if err != nil {
		fail(1, err)
	}
	fmt.Printf("the class and the exam %s are made; the PIN is %s\n", examID, o.pin)
}

// config is the load test the command line asks for, with this machine's readings.
func config(o options, accounts []string) loadtest.Config {
	cfg := loadtest.Config{Server: strings.TrimRight(o.server, "/"), PIN: o.pin, Accounts: accounts, Duration: o.duration, Ramp: o.ramp, Seed: o.seed,
		Logf: func(format string, args ...any) { fmt.Printf(time.Now().Format("15:04:05 ")+format+"\n", args...) }}
	if o.storms == "" {
		cfg.Storms = []time.Duration{o.duration / 2}
	} else {
		for _, field := range strings.Split(o.storms, ",") {
			at, err := time.ParseDuration(strings.TrimSpace(field))
			if err != nil {
				fail(2, "-storms:", err)
			}
			cfg.Storms = append(cfg.Storms, at)
		}
	}
	host := &loadtest.Host{}
	cfg.Sample = host.Sample
	return cfg
}

// report says what the test measured, and ends the command with 3 when an autosave took longer than the target.
func report(result *loadtest.Result, out string) {
	var report strings.Builder
	result.Summary.Markdown(&report)
	fmt.Println()
	fmt.Print(report.String())
	fmt.Printf("\n%d of %d students worked for %v. The results are in %s.\n", result.Ready, result.Students, result.Steady.Round(time.Second), out)
	for _, op := range result.Summary.Ops {
		if op.Op == loadtest.OpSave && op.P95MS > 300 {
			fmt.Printf("The 95th percentile of an autosave is %.0f ms: over the 300 ms target.\n", op.P95MS)
			os.Exit(3)
		}
	}
}

func writeResults(dir string, result *loadtest.Result) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(map[string]any{"students": result.Students, "ready": result.Ready, "steady_seconds": result.Steady.Seconds(), "summary": result.Summary}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), data, 0o644); err != nil {
		return err
	}
	file, err := os.Create(filepath.Join(dir, "machine.csv"))
	if err != nil {
		return err
	}
	defer file.Close()
	return result.WriteSeries(csv.NewWriter(file))
}
