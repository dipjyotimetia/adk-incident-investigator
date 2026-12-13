// Command eval scores the fault catalogue. Mock mode needs no API key.
// Live mode requires ANTHROPIC_API_KEY and calls Claude.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/eval"
	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
)

func main() {
	mode := flag.String("mode", "mock", "mock or live")
	fault := flag.String("fault", "", "one catalogue fault; empty runs the whole catalogue")
	flag.Parse()
	ctx := context.Background()
	var faults []domain.Fault
	if *fault != "" {
		f, ok := domain.FaultByName(*fault)
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown fault %s\n", *fault)
			os.Exit(2)
		}
		faults = []domain.Fault{f}
	} else {
		faults = domain.Faults
	}
	var models graph.Models
	switch *mode {
	case "mock":
		// RunMock builds its own model per fault.
	case "live":
		if os.Getenv("ANTHROPIC_API_KEY") == "" {
			fmt.Fprintln(os.Stderr, "live evals need ANTHROPIC_API_KEY; nothing was sent")
			os.Exit(2)
		}
		var err error
		models, err = liveModels(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %s\n", *mode)
		os.Exit(2)
	}
	failed := 0
	for _, f := range faults {
		var rep eval.Report
		var err error
		if *mode == "mock" {
			rep, err = eval.RunMock(ctx, f.Name)
		} else {
			rep, err = eval.Run(ctx, f, models)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s error: %v\n", f.Name, err)
			failed++
			continue
		}
		b, _ := json.Marshal(rep)
		fmt.Println(string(b))
		if !rep.Passed {
			failed++
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}

func liveModels(ctx context.Context) (graph.Models, error) {
	haiku, err := claude(ctx, env("MODEL_HAIKU", "claude-haiku-5-5"))
	if err != nil {
		return graph.Models{}, err
	}
	sonnet, err := claude(ctx, env("MODEL_SONNET", "claude-sonnet-5-5"))
	if err != nil {
		return graph.Models{}, err
	}
	opus, err := claude(ctx, env("MODEL_OPUS", "claude-opus-5-5"))
	if err != nil {
		return graph.Models{}, err
	}
	return graph.Models{Haiku: haiku, Sonnet: sonnet, Opus: opus}, nil
}

func claude(ctx context.Context, id string) (model.LLM, error) {
	return anthropicmodel.NewModel(ctx, id, anthropicmodel.ClientConfig{Backend: anthropicmodel.BackendAnthropic})
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
