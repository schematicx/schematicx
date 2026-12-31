// Package factory describes a software factory: its stations, its work items and the rules for how work moves through
// it.
package factory

import (
	"slices"
	"strings"
	"time"
)

// Definition is every factory in a definition folder, sorted by key.
type Definition struct {
	Factories []Factory
}

// Factory is one folder under factories/: its factory settings, its optional pr-summary.md and its stations.
type Factory struct {
	Key         string
	Name        string
	Letter      string
	Color       string
	Description string
	Model       string
	// SubissueDoneLabel marks a sub-issue whose work is merged; DefaultSubissueDoneLabel when the factory sets none.
	SubissueDoneLabel string
	SpawnLimits       SpawnLimits
	PRSummary         string
	Stations          []Station
}

// MaxPriority is the largest station priority: the largest integer a JSON number, and so the definition editor, keeps
// exactly.
const MaxPriority int64 = 1<<53 - 1

// Station is one stations/<name>.md file: its front matter and the prompt after it.
type Station struct {
	Name     string
	StartsOn StartsOn
	Tools    []Tool
	Next     Next
	WaitsFor string
	Spawns   []string
	Context  string
	Model    string
	Provider string
	// PostsAs names the configured identity whose token posts the station's PR comments; empty for the main token.
	PostsAs   string
	TimeLimit time.Duration
	MaxVisits int
	// Priority is a whole number from 0 to MaxPriority, 0 when left out; a waiting visit at a higher one starts first.
	Priority int
	// Skip, when set, passes over the station for a work item a finish sends there while its conditions hold.
	Skip   *Skip
	Prompt string
}

// Skip is when a finish that sends a work item to a station sends it on to To instead, with no agent started there.
type Skip struct {
	When *Requires
	To   string
}

// StartsOn says what starts a work item at a station.
type StartsOn struct {
	Label    string
	Schedule string
	Repos    []string
	Manual   bool
}

// Tool is a tool a station's agent may use, with its settings when it has any.
type Tool struct {
	Name     string
	Settings ToolSettings
}

// ToolSettings are the settings a tool may carry; create_issue uses all three.
type ToolSettings struct {
	MaxOpen  int
	Approval string
	Into     string
}

// DefaultSubissueDoneLabel is the label of a merged sub-issue for a factory that sets no subissue_done_label.
const DefaultSubissueDoneLabel = "factory:subissue-done"

// SubissueDone is the label that marks a sub-issue of this factory's work items as merged.
func (f Factory) SubissueDone() string {
	if label := strings.TrimSpace(f.SubissueDoneLabel); label != "" {
		return label
	}
	return DefaultSubissueDoneLabel
}

// The CLIs a station's agent can run on.
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// RunsOn is the CLI the station's agent runs on: its provider, ProviderClaude when it sets none.
func (s Station) RunsOn() string {
	if s.Provider == "" {
		return ProviderClaude
	}
	return s.Provider
}

// IsWaitStation reports whether the station only waits: it has waits_for and no prompt, so no agent runs there.
func (s Station) IsWaitStation() bool {
	return s.WaitsFor != "" && strings.TrimSpace(s.Prompt) == ""
}

// IsReviewStation reports whether the station reviews: an agent station that lists read_pr and none of Edit, Write
// and Bash, so it reads the PR and cannot change it.
func (s Station) IsReviewStation() bool {
	if s.IsWaitStation() || !s.Lists("read_pr") {
		return false
	}
	return !s.Lists("Edit") && !s.Lists("Write") && !s.Lists("Bash")
}

// Merges reports whether the station lists merge_pr.
func (s Station) Merges() bool {
	return s.Lists("merge_pr")
}

// Lists reports whether the station lists the tool with that name.
func (s Station) Lists(tool string) bool {
	return slices.ContainsFunc(s.Tools, func(t Tool) bool { return t.Name == tool })
}

// MergeStation returns the factory's station that lists merge_pr, false when none does.
func MergeStation(factory Factory) (Station, bool) {
	for _, station := range factory.Stations {
		if station.Merges() {
			return station, true
		}
	}
	return Station{}, false
}
