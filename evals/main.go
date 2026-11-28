// Command rak-evals builds RAK's eval briefs the way RAK does, against the
// real Inframan and GitHub, and records what each came to: whether a pull
// request opened, how the release and the smoke test went, the cost and the
// minutes. Every run spends money (about $3 a brief): it needs
// --approve-spend, given only once a person has approved the spend. With
// --dry-run it only checks the briefs, and calls nothing.
//
// See README.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	sdk "github.com/inframan-tech/inframan-go"
	rakengine "github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator"
)

// costPerBrief is what one brief cost by hand (site-builder-test: $2.92).
const costPerBrief = 3.0

type options struct {
	dryRun   bool
	approve  bool
	only     []string
	briefs   string
	out      string
	keep     bool
	timeout  time.Duration
	poll     time.Duration
	parallel int
}

func main() {
	var o options
	var only string
	flag.BoolVar(&o.dryRun, "dry-run", false, "check the briefs and stop: nothing is called")
	flag.BoolVar(&o.approve, "approve-spend", false, "run for real: builds each brief on Inframan and GitHub, about $3 a brief")
	flag.StringVar(&only, "only", "", "the briefs to run, by name, separated by commas (all unless given)")
	flag.StringVar(&o.briefs, "briefs", "briefs", "the folder of briefs, each <name>/SPEC.md")
	flag.StringVar(&o.out, "out", "", "the results file (results/<time>.json unless given)")
	flag.BoolVar(&o.keep, "keep", false, "leave each eval's application running (deactivated unless given)")
	flag.DurationVar(&o.timeout, "timeout", 3*time.Hour, "how long one brief may take, fix builds included")
	flag.DurationVar(&o.poll, "poll", 15*time.Second, "how often a brief's builds are read")
	flag.IntVar(&o.parallel, "parallel", 1, "how many briefs build at once")
	flag.Parse()
	if only != "" {
		o.only = strings.Split(only, ",")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "rak-evals:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, o options, stdout io.Writer) error {
	briefs, problems, err := LoadBriefs(o.briefs)
	if err != nil {
		return err
	}
	briefs, err = pick(briefs, o.only)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		names := make([]string, 0, len(problems))
		for name := range problems {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			for _, p := range problems[name] {
				fmt.Fprintf(stdout, "%s: %s\n", name, p)
			}
		}
		return fmt.Errorf("%d of the briefs are not specs RAK's planner would propose", len(problems))
	}
	if o.dryRun {
		w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "BRIEF\tTITLE\tCHARACTERS")
		for _, b := range briefs {
			fmt.Fprintf(w, "%s\t%s\t%d\n", b.Name, b.Title, len(b.Markdown))
		}
		w.Flush()
		fmt.Fprintf(stdout, "%d briefs are specs RAK's planner would propose. A run of them costs about $%.0f.\n",
			len(briefs), costPerBrief*float64(len(briefs)))
		return nil
	}
	if !o.approve {
		return fmt.Errorf("a run builds %d apps on Inframan and GitHub and costs about $%.0f (a run of a builder may spend up to $8 on step 1 and $20 on the steps after it): "+
			"pass --approve-spend once a person has approved it, or --dry-run to check the briefs alone",
			len(briefs), costPerBrief*float64(len(briefs)))
	}

	cfg, err := configFromEnv()
	if err != nil {
		return err
	}
	platform, gh, engineImage, err := connect(cfg)
	if err != nil {
		return err
	}
	st := newMemStore()
	host, _ := os.Hostname()
	runID := time.Now().UTC().Format("0102-1504")
	engine := orchestrator.New(orchestrator.Config{
		InfrastructureID: cfg.infrastructureID,
		Branch:           "main",
		Worker:           "rak-evals-" + host + "-" + runID,
		Poll:             10 * time.Second,
		KitURL:           cfg.kitURL,
		KitKeySecret:     cfg.kitSecret,
		EngineImage:      engineImage,
	}, st, platform, gh)
	return evaluate(ctx, o, briefs, st, engine, platform, runID, stdout)
}

// engine is the orchestrator, as the evals drive it.
type engine interface {
	Run(ctx context.Context) error
}

// deactivator is what the evals ask of Inframan themselves: an eval's
// application stopped once it is recorded.
type deactivator interface {
	Deactivate(ctx context.Context, appID string) error
}

// lockedWriter is one writer for the briefs' goroutines.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// evaluate runs the briefs through eng over st and writes the results.
func evaluate(ctx context.Context, o options, briefs []Brief, st *memStore, eng engine, platform deactivator, runID string, w io.Writer) error {
	stdout := &lockedWriter{w: w}
	user, err := st.UpsertGoogleUser(ctx, "evals@rak.invalid", "RAK evals", "rak-evals")
	if err != nil {
		return err
	}
	out := o.out
	if out == "" {
		out = filepath.Join("results", runID+".json")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	logs := strings.TrimSuffix(out, ".json")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return err
	}

	engineCtx, stopEngine := context.WithCancel(ctx)
	defer stopEngine()
	engineErr := make(chan error, 1)
	go func() { engineErr <- eng.Run(engineCtx) }()
	// The briefs wait while the orchestrator runs: once it stops, so do they.
	ctx, stopBriefs := context.WithCancel(ctx)
	defer stopBriefs()

	results := make([]Result, len(briefs))
	sem := make(chan struct{}, max(1, o.parallel))
	done := make(chan int, len(briefs))
	for i, b := range briefs {
		go func(i int, b Brief) {
			sem <- struct{}{}
			defer func() { <-sem; done <- i }()
			logFile, err := os.Create(filepath.Join(logs, b.Name+".log"))
			if err != nil {
				results[i] = Result{Brief: b.Name, Title: b.Title, Error: err.Error(), Release: OutcomeNotReached, Smoke: OutcomeNotReached}
				return
			}
			defer logFile.Close()
			r := &runner{st: st, user: user, runID: runID, poll: o.poll, timeout: o.timeout, now: time.Now, log: logFile}
			results[i] = r.one(ctx, b)
			// Both of the eval's applications, the app's and the builder's,
			// are stopped.
			for _, appID := range []string{results[i].AppID, results[i].BuilderAppID} {
				if appID == "" || o.keep {
					continue
				}
				stopCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
				if err := platform.Deactivate(stopCtx, appID); err != nil {
					fmt.Fprintf(logFile, "deactivating %s: %v\n", appID, err)
				}
				cancel()
			}
			fmt.Fprintf(stdout, "%s: %s, release %s, smoke %s, $%.2f, %.0f min\n", b.Name, results[i].Status,
				results[i].Release, results[i].Smoke, results[i].CostUSD, results[i].Minutes)
		}(i, b)
	}
	var stopped error
	for finished := 0; finished < len(briefs); {
		select {
		case <-done:
			finished++
		case err := <-engineErr:
			// The orchestrator stopped while briefs still wait on it: they would
			// wait for good, so they end with what is recorded.
			if err == nil {
				err = errors.New("it stopped")
			}
			stopped = fmt.Errorf("the orchestrator: %w", err)
			stopBriefs()
			engineErr = nil
		}
	}
	stopEngine()
	if err := writeResults(out, results); err != nil {
		return errors.Join(stopped, err)
	}
	printTable(stdout, results)
	fmt.Fprintf(stdout, "Results: %s, each brief's build log beside it in %s/\n", out, logs)
	return stopped
}

func writeResults(path string, results []Result) error {
	raw, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func printTable(w io.Writer, results []Result) {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "BRIEF\tSTATUS\tPR\tRELEASE\tSMOKE\tCOST\tMINUTES\tBUILDS")
	var cost, minutes float64
	live := 0
	for _, r := range results {
		pr := "no"
		if r.PROpened {
			pr = "yes"
		}
		if r.Status == "live" {
			live++
		}
		cost += r.CostUSD
		minutes += r.Minutes
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t$%.2f\t%.0f\t%d\n", r.Brief, r.Status, pr, r.Release, r.Smoke, r.CostUSD, r.Minutes, r.Builds)
	}
	fmt.Fprintf(t, "%d of %d live\t\t\t\t\t$%.2f\t%.0f\t\n", live, len(results), cost, minutes)
	t.Flush()
}

// pick keeps the briefs only names, in its order; all when only is empty.
func pick(briefs []Brief, only []string) ([]Brief, error) {
	if len(only) == 0 {
		return briefs, nil
	}
	byName := map[string]Brief{}
	for _, b := range briefs {
		byName[b.Name] = b
	}
	var out []Brief
	for _, name := range only {
		b, ok := byName[strings.TrimSpace(name)]
		if !ok {
			return nil, fmt.Errorf("there is no brief %q", name)
		}
		out = append(out, b)
	}
	return out, nil
}

// config is what a run needs of its environment: the same settings as RAK's
// api (docs/plans/rak-platform.md, C4).
type config struct {
	inframanURL      string
	instanceID       string
	token            string
	infrastructureID string
	github           githubapp.Config
	// kitURL is RAK Kit's address (KIT_PUBLIC_URL, Prod's unless given), and
	// kitSecret the secret its app keys are made from (RAK_SESSION_SECRET,
	// rak-session-secret on Prod): each eval's app is given its key.
	kitURL    string
	kitSecret []byte
}

func configFromEnv() (config, error) {
	var missing []string
	get := func(key string) string {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			missing = append(missing, key)
		}
		return v
	}
	c := config{
		inframanURL:      get("INFRAMAN_URL"),
		instanceID:       get("INFRAMAN_INSTANCE_ID"),
		infrastructureID: get("RAK_INFRASTRUCTURE_ID"),
		token:            strings.TrimSpace(os.Getenv("INFRAMAN_TOKEN")),
	}
	c.github.Org = get("RAK_GITHUB_ORG")
	appID, installation := get("RAK_GITHUB_APP_ID"), get("RAK_GITHUB_INSTALLATION_ID")
	key := get("RAK_GITHUB_APP_PRIVATE_KEY_FILE")
	c.kitSecret = []byte(get("RAK_SESSION_SECRET"))
	c.kitURL = strings.TrimSuffix(strings.TrimSpace(os.Getenv("KIT_PUBLIC_URL")), "/")
	if len(missing) > 0 {
		return c, fmt.Errorf("set %s (README.md)", strings.Join(missing, ", "))
	}
	var err error
	if c.github.AppID, err = strconv.ParseInt(appID, 10, 64); err != nil {
		return c, fmt.Errorf("RAK_GITHUB_APP_ID %q is not a number", appID)
	}
	if c.github.InstallationID, err = strconv.ParseInt(installation, 10, 64); err != nil {
		return c, fmt.Errorf("RAK_GITHUB_INSTALLATION_ID %q is not a number", installation)
	}
	if c.github.PrivateKeyPEM, err = os.ReadFile(key); err != nil {
		return c, fmt.Errorf("RAK_GITHUB_APP_PRIVATE_KEY_FILE: %w", err)
	}
	return c, nil
}

// connect is Inframan, as RAK's service account or a person's token, and
// GitHub, as RAK's App; and RAK's engine's image, which an app given a server
// is built FROM, read from RAK's own engine service on the same
// infrastructure (docs/plans/engine-switch.md).
func connect(c config) (inframan.Platform, githubapp.GitHub, func(context.Context) (string, error), error) {
	tokens := sdk.GoogleWorkloadIdentity(c.inframanURL, c.instanceID)
	if c.token != "" {
		tokens = sdk.StaticToken(c.token)
	}
	client, err := sdk.New(c.inframanURL, sdk.WithInstance(c.instanceID), sdk.WithTokenSource(tokens), sdk.WithUserAgent("rak-evals"))
	if err != nil {
		return nil, nil, nil, err
	}
	gh, err := githubapp.NewApp(c.github)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("GitHub: %w", err)
	}
	images := rakengine.NewImages(client, rakengine.ImageOptions{InfrastructureID: c.infrastructureID})
	return inframan.NewSDK(client), gh, images.Image, nil
}
