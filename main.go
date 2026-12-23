package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"

	"github.com/ccharri26/Distributed-Load-Tester/internal/orchestrator"
	"github.com/ccharri26/Distributed-Load-Tester/internal/provisioner"
)

func main() {
	specPath := flag.String("spec", "test-specs/standard_run.json", "path to load test JSON spec")
	jsonOutput := flag.Bool("json", false, "write worker results as JSON to stdout")
	flag.Parse()

	ctx := context.Background()

	workerProvisioner, err := provisioner.NewDocker("load-tester-worker:test")
	if err != nil {
		log.Fatalf("failed to create Docker provisioner: %v", err)
	}

	service := orchestrator.New(workerProvisioner)

	results, err := service.Run(ctx, *specPath)
	if err != nil {
		log.Fatalf("failed to run load test: %v", err)
	}

	if *jsonOutput {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(results); err != nil {
			log.Fatalf("failed to encode results as JSON: %v", err)
		}
		return
	}

	log.Printf("Load test results: %+v", results)
}
