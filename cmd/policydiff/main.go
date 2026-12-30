// Command policydiff compares two snapshots of Recourse policies.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aponysus/recourse/policy"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("policydiff", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "write changes as a JSON array")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: policydiff [-json] BEFORE AFTER")
		fmt.Fprintln(stderr, "Each source is a file or HTTP(S) URL containing a JSON array of policies.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() != 2 {
		flags.Usage()
		return 2
	}

	before, err := load(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "before:", err)
		return 2
	}
	after, err := load(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(stderr, "after:", err)
		return 2
	}
	changes := diff(before, after)
	if *asJSON {
		err = json.NewEncoder(stdout).Encode(changes)
	} else {
		_, err = io.WriteString(stdout, report(changes))
	}
	if err != nil {
		fmt.Fprintln(stderr, "writing diff:", err)
		return 2
	}
	if len(changes) != 0 {
		return 1
	}
	return 0
}

type snapshot map[policy.PolicyKey]policy.EffectivePolicy

func openSource(source string) (io.ReadCloser, error) {
	if !strings.HasPrefix(source, "http://") && !strings.HasPrefix(source, "https://") {
		return os.Open(source)
	}
	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	return resp.Body, nil
}

func load(source string) (snapshot, error) {
	r, err := openSource(source)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	var entries []policy.EffectivePolicy
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entries); err != nil {
		return nil, err
	}
	if entries == nil {
		return nil, fmt.Errorf("expected a policy array, got null")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("expected exactly one policy array")
	}

	policies := make(snapshot, len(entries))
	for i, entry := range entries {
		if strings.TrimSpace(entry.Key.Name) == "" {
			return nil, fmt.Errorf("policy %d: missing key.name", i+1)
		}
		if _, exists := policies[entry.Key]; exists {
			return nil, fmt.Errorf("duplicate policy key %q", entry.Key)
		}
		normalized, err := entry.Normalize()
		if err != nil {
			return nil, fmt.Errorf("policy %q: %w", entry.Key, err)
		}
		policies[entry.Key] = normalized
	}
	return policies, nil
}
