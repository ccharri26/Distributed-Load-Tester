package main

import (
	"flag"
	"fmt"
	"log"

	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

func main() {
	targetURL := flag.String(
		"url",
		"",
		"Target URL to load test",
	)

	method := flag.String(
		"method",
		"GET",
		"HTTP method",
	)

	rps := flag.Int(
		"rps",
		0,
		"Requests per second",
	)

	duration := flag.Duration(
		"duration",
		0,
		"How long to run the test",
	)

	numberOfWorkers := flag.Int(
		"number_of_workers",
		10,
		"Maximum concurrent requests",
	)

	flag.Parse()

	testSpec := testplan.Spec{
		TargetURL:       *targetURL,
		Method:          *method,
		RPS:             *rps,
		Duration:        testplan.Duration{Duration: *duration},
		NumberOfWorkers: *numberOfWorkers,
	}

	testSpec.ApplyDefaults()

	if err := testSpec.Validate(); err != nil {
		log.Fatal(err)
	}

	fmt.Printf("%+v\n", testSpec)
}
