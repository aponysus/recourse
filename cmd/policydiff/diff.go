package main

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/aponysus/recourse/policy"
)

type change struct {
	Key      policy.PolicyKey `json:"key"`
	Kind     string           `json:"kind"`
	Fields   []fieldChange    `json:"fields,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
}

type fieldChange struct {
	Path   string `json:"path"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

func diff(before, after snapshot) []change {
	changes := []change{}
	for key, old := range before {
		next, ok := after[key]
		if !ok {
			changes = append(changes, change{Key: key, Kind: "removed"})
			continue
		}
		c := change{Key: key, Kind: "modified"}
		c.compare("", reflect.ValueOf(old), reflect.ValueOf(next))
		if len(c.Fields) == 0 {
			continue
		}
		if next.Retry.MaxAttempts > old.Retry.MaxAttempts {
			c.Warnings = append(c.Warnings, "retry attempts increased")
		}
		if budgetRemoved(old.Retry.Budget, next.Retry.Budget) {
			c.Warnings = append(c.Warnings, "retry budget removed")
		}
		if budgetRemoved(old.Hedge.Budget, next.Hedge.Budget) {
			c.Warnings = append(c.Warnings, "hedge budget removed")
		}
		changes = append(changes, c)
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			changes = append(changes, change{Key: key, Kind: "added"})
		}
	}
	slices.SortFunc(changes, func(a, b change) int {
		return cmp.Or(strings.Compare(a.Key.Namespace, b.Key.Namespace), strings.Compare(a.Key.Name, b.Key.Name))
	})
	return changes
}

// Match the executor's budget lookup in retry.allowAttempt.
func budgetRemoved(old, next policy.BudgetRef) bool {
	return strings.TrimSpace(old.Name) != "" && strings.TrimSpace(next.Name) == ""
}

// Use the schema's JSON names, including for optional fields that became empty.
// Resolution and normalization metadata (json:"-") are not policy settings.
func (c *change) compare(prefix string, old, next reflect.Value) {
	for i := 0; i < old.NumField(); i++ {
		name, _, _ := strings.Cut(old.Type().Field(i).Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		a, b := old.Field(i), next.Field(i)
		if a.Kind() == reflect.Struct {
			c.compare(prefix+name+".", a, b)
		} else if !reflect.DeepEqual(a.Interface(), b.Interface()) {
			c.Fields = append(c.Fields, fieldChange{prefix + name, a.Interface(), b.Interface()})
		}
	}
}

func report(changes []change) string {
	if len(changes) == 0 {
		return "No policy changes.\n"
	}
	var out strings.Builder
	for _, c := range changes {
		fmt.Fprintf(&out, "%s %q\n", c.Kind, c.Key)
		for _, f := range c.Fields {
			fmt.Fprintf(&out, "  %s: %#v -> %#v\n", f.Path, f.Before, f.After)
		}
		for _, warning := range c.Warnings {
			fmt.Fprintf(&out, "  WARNING: %s\n", warning)
		}
	}
	return out.String()
}
