package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/alepar/superpowers-wf/go/superauto"
)

const suiteMeasurementVerb = "__suite-measurement"

// suiteMeasurementCommand is an I/O boundary. Normal mode retains the exact
// emitted envelope; observe mode only reads, making it eligible for shell.Observe.
func suiteMeasurementCommand(args []string, stdout, stderr io.Writer) int {
	observe := len(args) > 0 && args[0] == "--observe"
	if observe {
		args = args[1:]
	}
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "--") {
		fmt.Fprintln(stderr, "usage: super __suite-measurement [--observe] <runDir>")
		return 2
	}
	worktree, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	check, _ := superauto.EvaluateSuiteMeasurement(context.Background(), worktree, args[0])
	data, err := json.Marshal(check)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	data = append(data, '\n')
	// An empty reference means the directory did not pass actual-root binding.
	// Such a rejection is data, and must never cause writes outside the checkout.
	if !observe && check.MeasurementRef != "" {
		dir := filepath.Dir(check.MeasurementRef)
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if check.Revalidation != nil {
			proof, err := json.Marshal(check.Revalidation)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			if err = retainSuiteMeasurement(filepath.Join(dir, "suite-revalidation.json"), append(proof, '\n')); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		if err = retainSuiteMeasurement(filepath.Join(dir, "sweep-check.json"), data); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	n, err := stdout.Write(data)
	if err != nil || n != len(data) {
		fmt.Fprintf(stderr, "emitting suite measurement: %v (wrote %d/%d bytes)\n", err, n, len(data))
		return 1
	}
	return 0
}

func retainSuiteMeasurement(path string, data []byte) error {
	// Replace the named artifact, rather than following an existing symlink.
	f, err := os.CreateTemp(filepath.Dir(path), ".suite-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0644); err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}
