package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxHistory = 10

type Job struct {
	Name         string      `json:"name"`
	IntervalMin  int         `json:"interval_min"`
	ToleranceMin int         `json:"tolerance_min"`
	History      []time.Time `json:"history"`
}

type JobStore struct {
	Jobs []Job `json:"jobs"`
}

const dataFile = ".croncheck/jobs.json"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	switch cmd {
	case "add":
		handleAdd(os.Args[2:])
	case "heartbeat":
		handleHeartbeat(os.Args[2:])
	case "check":
		handleCheck()
	case "list":
		handleList()
	case "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Usage:
  go run main.go add --name <name> --interval <minutes> --tolerance <minutes>
  go run main.go heartbeat <name>
  go run main.go check
  go run main.go list`)
}

func parsePositiveInt(raw string, flagName string) (int, bool) {
	val, err := strconv.Atoi(raw)
	if err != nil || val <= 0 {
		fmt.Fprintf(os.Stderr, "Error: --%s must be a positive integer, got: %s\n", flagName, raw)
		return 0, false
	}
	return val, true
}

func handleAdd(args []string) {
	var name string
	var interval, tolerance int
	var hasInterval, hasTolerance bool

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--name":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "Error: --name requires a value")
				os.Exit(1)
			}
			name = args[i+1]
			i++
		case "--interval":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "Error: --interval requires a value")
				os.Exit(1)
			}
			interval, hasInterval = parsePositiveInt(args[i+1], "interval")
			if !hasInterval {
				os.Exit(1)
			}
			i++
		case "--tolerance":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "Error: --tolerance requires a value")
				os.Exit(1)
			}
			tolerance, hasTolerance = parsePositiveInt(args[i+1], "tolerance")
			if !hasTolerance {
				os.Exit(1)
			}
			i++
		}
	}

	if name == "" {
		fmt.Fprintln(os.Stderr, "Error: --name is required")
		os.Exit(1)
	}
	if !hasInterval {
		fmt.Fprintln(os.Stderr, "Error: --interval is required")
		os.Exit(1)
	}
	if !hasTolerance {
		fmt.Fprintln(os.Stderr, "Error: --tolerance is required")
		os.Exit(1)
	}

	store, err := loadJobs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	for i := range store.Jobs {
		if store.Jobs[i].Name == name {
			store.Jobs[i].IntervalMin = interval
			store.Jobs[i].ToleranceMin = tolerance
			fmt.Printf("Job '%s' updated\n", name)
			saveJobs(store)
			return
		}
	}

	job := Job{
		Name:         name,
		IntervalMin:  interval,
		ToleranceMin: tolerance,
	}
	store.Jobs = append(store.Jobs, job)
	if err := saveJobs(store); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Job '%s' added\n", name)
}

func handleHeartbeat(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Error: job name required")
		os.Exit(1)
	}
	name := args[0]

	store, err := loadJobs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	found := false
	now := time.Now()
	for i := range store.Jobs {
		if store.Jobs[i].Name == name {
			store.Jobs[i].History = append(store.Jobs[i].History, now)
			if len(store.Jobs[i].History) > maxHistory {
				store.Jobs[i].History = store.Jobs[i].History[len(store.Jobs[i].History)-maxHistory:]
			}
			found = true
			break
		}
	}

	if !found {
		fmt.Fprintf(os.Stderr, "Error: job '%s' not found\n", name)
		os.Exit(1)
	}

	if err := saveJobs(store); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Heartbeat recorded for '%s' at %s\n", name, now.Format("2006-01-02 15:04:05"))
}

func handleCheck() {
	store, err := loadJobs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if len(store.Jobs) == 0 {
		fmt.Println("No jobs configured")
		return
	}

	now := time.Now()
	hasDelayed := false

	for _, job := range store.Jobs {
		if len(job.History) == 0 {
			fmt.Printf("[%s] WARNING: Never received a heartbeat\n", job.Name)
			hasDelayed = true
			continue
		}

		lastHb := job.History[len(job.History)-1]
		deadline := lastHb.Add(time.Duration(job.IntervalMin+job.ToleranceMin) * time.Minute)

		if now.After(deadline) {
			delayed := now.Sub(lastHb.Add(time.Duration(job.IntervalMin) * time.Minute))
			fmt.Printf("[%s] DELAYED: last heartbeat %s, deadline %s, delayed by %v\n",
				job.Name,
				lastHb.Format("2006-01-02 15:04:05"),
				deadline.Format("2006-01-02 15:04:05"),
				delayed.Round(time.Minute))
			hasDelayed = true
		} else {
			fmt.Printf("[%s] OK: last heartbeat %s, deadline %s\n",
				job.Name,
				lastHb.Format("2006-01-02 15:04:05"),
				deadline.Format("2006-01-02 15:04:05"))
		}
	}

	if !hasDelayed {
		fmt.Println("\nAll jobs are running on schedule.")
	}
}

func handleList() {
	store, err := loadJobs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if len(store.Jobs) == 0 {
		fmt.Println("No jobs configured")
		return
	}

	fmt.Printf("%-20s %-12s %-12s %-22s %s\n", "NAME", "INTERVAL", "TOLERANCE", "LAST HEARTBEAT", "HISTORY")
	fmt.Println(strings.Repeat("-", 90))

	for _, job := range store.Jobs {
		lastHb := "never"
		if len(job.History) > 0 {
			lastHb = job.History[len(job.History)-1].Format("2006-01-02 15:04:05")
		}
		fmt.Printf("%-20s %-12d %-12d %-22s %d/%d\n",
			job.Name, job.IntervalMin, job.ToleranceMin, lastHb, len(job.History), maxHistory)
	}
}

func getDataFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return dataFile
	}
	return filepath.Join(home, dataFile)
}

func loadJobs() (*JobStore, error) {
	path := getDataFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &JobStore{}, nil
		}
		return nil, fmt.Errorf("failed to read jobs file: %w", err)
	}

	var store JobStore
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("failed to parse jobs file: %w", err)
	}
	return &store, nil
}

func saveJobs(store *JobStore) error {
	path := getDataFilePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal jobs: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write jobs file: %w", err)
	}
	return nil
}
