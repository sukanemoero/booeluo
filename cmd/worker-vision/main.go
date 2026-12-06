// Command worker-vision is the vision recognition worker role (S2): it
// runs the shared worker runtime with the vision step handler
// (internal/modules/vision), the OpenRouter/OpenAI-compatible vision
// adapter and the campaign budget gate.
//
//	worker-vision -provider-config vision.yaml -check
//	worker-vision -provider-config vision.yaml -print-plan
//
// -check validates the provider configuration, reads the key file (never
// printed), and checks the campaign ledger status; nothing is sent.
// -print-plan prints the vision request plan and cost estimate for a
// 1536x1536 derivative.
//
// Serving needs integration points owned by other teams and the lead (see
// Compose): the config role "worker-vision" (postgres + nats sections),
// the JetStream consumer for the vision step, the fenced observation
// committer (vision.Committer), the verified revision reader and the
// preprocessing derivative source. Until they exist, running without
// -check/-print-plan exits with an explanation instead of serving.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/content"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/budget"
	"github.com/sukanemoero/booeluo/internal/infrastructure/providers"
	"github.com/sukanemoero/booeluo/internal/modules/providerstep"
	"github.com/sukanemoero/booeluo/internal/modules/vision"
	"github.com/sukanemoero/booeluo/internal/runtime/worker"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("worker-vision", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("provider-config", os.Getenv("BOOELUO_PROVIDER_CONFIG"), "provider config YAML (default $BOOELUO_PROVIDER_CONFIG)")
	check := fs.Bool("check", false, "validate configuration, key file and ledger; send nothing")
	printPlan := fs.Bool("print-plan", false, "print the vision request plan and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *cfgPath == "" {
		fmt.Fprintln(stderr, "worker-vision: -provider-config or BOOELUO_PROVIDER_CONFIG is required")
		return 2
	}
	cfg, err := providers.LoadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "worker-vision:", err)
		return 1
	}
	if *printPlan {
		cfg.Connection.APIKeyFile = ""
		ad, err := providers.Build(cfg)
		if err != nil || ad.Vision == nil {
			fmt.Fprintln(stderr, "worker-vision: invalid vision configuration:", err)
			return 1
		}
		_ = json.NewEncoder(stdout).Encode(ad.Vision.Plan(1536, 1536))
		return 0
	}
	ad, err := providers.Build(cfg)
	if err != nil || ad.Vision == nil {
		fmt.Fprintln(stderr, "worker-vision: invalid vision configuration:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	led := budget.NewCLI()
	st, err := led.Status(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "worker-vision: campaign ledger unavailable:", err)
		return 1
	}
	if *check {
		_ = json.NewEncoder(stdout).Encode(map[string]any{"ok": true, "connection": cfg.Connection.Name,
			"model": cfg.Vision.Model, "routing": cfg.Vision.Routing, "ledger": st})
		return 0
	}
	fmt.Fprintln(stderr, "worker-vision: serving is not wired yet: needs config role worker-vision, the vision JetStream consumer, "+
		"vision.Committer (fenced observations), content.RevisionReader and the preprocessing DerivativeSource; use -check or -print-plan")
	return 3
}

// Deps are the integration points of a serving worker.
type Deps struct {
	Source      worker.Source
	Steps       worker.StepStore
	Jobs        worker.JobReader
	Revisions   content.RevisionReader
	Derivatives providerstep.DerivativeSource
	Profiles    vision.ProfileReader
	Commit      vision.Committer
	Recorder    budget.Recorder
	Ledger      budget.Ledger
}

// Compose builds the runtime from deps: the vision adapter guarded by the
// campaign ledger gate (paid concurrency 1 in-process, global via the
// ledger) and recorded in provider_requests.
func Compose(deps Deps, ad providers.Adapters, cfg providers.Config, profile jobs.Profile, phase budget.Phase,
	opts worker.Options, log *slog.Logger) (*worker.Runtime, error) {
	if ad.Vision == nil {
		return nil, errors.New("worker-vision: no vision adapter")
	}
	gate, err := budget.NewGate(deps.Ledger, phase, log)
	if err != nil {
		return nil, err
	}
	h, err := vision.New(vision.Options{
		Profile: profile, Revisions: deps.Revisions, Derivatives: deps.Derivatives, Profiles: deps.Profiles,
		Recognizer: ad.Vision, Commit: deps.Commit, Routing: cfg.Vision.Routing, Upstream: cfg.Vision.Routing.Upstream(),
		Price: cfg.Vision.Prices.Snapshot, Bounds: budget.FormatBounds("max_tokens", cfg.Vision.MaxTokens),
		Guard: providerstep.Guard{Gate: gate, Recorder: deps.Recorder, Connection: cfg.Connection.Name, Dialect: string(cfg.Connection.Dialect)},
		Log:   log,
	})
	if err != nil {
		return nil, err
	}
	return worker.New(deps.Source, deps.Steps, deps.Jobs, h, opts)
}

// Profile returns the immutable vision profile pinned by cfg.
func Profile(id string, cfg providers.Config, ad providers.Adapters) (jobs.Profile, error) {
	params, err := jobs.CanonicalParams(ad.Vision.Params())
	if err != nil {
		return jobs.Profile{}, err
	}
	p := jobs.Profile{ID: id, Capability: jobs.CapabilityVision, Provider: cfg.Connection.Target, Model: cfg.Vision.Model,
		ModelRevision: "unpinned", PreprocessingFingerprint: "remote-whole-1536", Connection: cfg.Connection.Name,
		ContractVersion: providers.VisionPromptID, Params: params}
	return p, p.Validate()
}
