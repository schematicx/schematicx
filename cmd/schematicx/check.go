package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

const examplesDir = "examples"

type checkOptions struct {
	// home is the --home flag; empty means check reads no config.
	home string
	// gateway is the --gateway flag, the folder of the gateway that holds the home's identities; empty means the home's
	// config names them.
	gateway string
	now     func() time.Time
}

// checkSettings are what a home's config, and its gateway's settings, add to check: the zone schedules run in, and the served repos and the
// identity, outside reviewer and MCP server names when known.
type checkSettings struct {
	zone       *time.Location
	served     []string
	identities []string
	outside    []string
	mcpServers []string
	jira       map[string][]string
	hasCfg     bool
}

func loadCheckSettings(flagHome, gatewayFolder string) (checkSettings, error) {
	settings := checkSettings{zone: time.UTC}
	if flagHome == "" {
		return settings, nil
	}
	home, err := resolveHome(flagHome)
	if err != nil {
		return settings, err
	}
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		if gatewayFolder != "" {
			return settings, fmt.Errorf("--gateway is checked against the home's config.yaml: %w", err)
		}
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	settings.zone = cfg.ScheduleLocation()
	settings.hasCfg = true
	settings.served = servedRepos(cfg)
	settings.identities = identityNames(cfg)
	settings.outside = outsideReviewerNames(cfg)
	settings.mcpServers = mcpServerNames(cfg)
	settings.jira = jiraStatusStations(cfg)
	if gatewayFolder == "" {
		return settings, nil
	}
	if refusal := refuseGatewaysSettings(cfg); refusal != "" {
		return settings, errors.New(refusal)
	}
	gw, err := config.LoadGateway(gatewayFolder)
	if err != nil {
		return settings, err
	}
	settings.identities = slices.Sorted(maps.Keys(gw.Identities))
	if err := checkAnnounced(cfg, gatewayjobs.Settings{Identities: settings.identities, Repos: gw.Repos}); err != nil {
		return settings, err
	}
	return settings, nil
}

func check(opts checkOptions, folders []string, stdout, stderr io.Writer, logger *slog.Logger) int {
	settings, err := loadCheckSettings(opts.home, opts.gateway)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(folders) == 0 {
		entries, err := os.ReadDir(examplesDir)
		if err != nil {
			fmt.Fprintf(stderr, "list examples: %v\n", err)
			return 1
		}
		for _, entry := range entries {
			if entry.IsDir() {
				folders = append(folders, filepath.Join(examplesDir, entry.Name()))
			}
		}
	}
	code := 0
	for _, folder := range folders {
		logger.Debug("reading definition", "folder", folder)
		def, err := definition.Read(folder)
		if err == nil && settings.hasCfg {
			problems := append(definition.CheckRepos(def, settings.served),
				definition.CheckIdentities(def, settings.identities, settings.outside)...)
			problems = append(problems, definition.CheckMCPServers(def, settings.mcpServers)...)
			problems = append(problems, definition.CheckJiraStatuses(def, settings.jira)...)
			if len(problems) > 0 {
				err = problems
			}
		}
		if err != nil {
			printDefinitionError(stderr, folder, err)
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "ok %s\n", folder)
		printSchedules(stdout, def, opts.now(), settings.zone)
		fmt.Fprintf(stdout, "labels %s:\n", folder)
		for _, label := range definition.LabelNames(def) {
			fmt.Fprintf(stdout, "  %s\n", label)
		}
	}
	return code
}

// printSchedules writes the next three runs of each scheduled station, in RFC 3339 in zone.
func printSchedules(w io.Writer, def factory.Definition, now time.Time, zone *time.Location) {
	for _, f := range def.Factories {
		for _, station := range f.Stations {
			text := strings.TrimSpace(station.StartsOn.Schedule)
			if text == "" {
				continue
			}
			cron, err := factory.Parse(text)
			if err != nil {
				continue
			}
			runs := cron.NextRuns(now, zone, 3)
			times := make([]string, len(runs))
			for i, run := range runs {
				times[i] = run.In(zone).Format(time.RFC3339)
			}
			fmt.Fprintf(w, "schedule %s (%s, %s): %s\n", station.Name, text, zone, strings.Join(times, ", "))
		}
	}
}

// printDefinitionError writes each problem from definition.Read on its own line, with its file joined to folder.
// jiraStatusStations is, per project of cfg's jira block, the station keys its statuses name.
func jiraStatusStations(cfg config.Config) map[string][]string {
	if cfg.Jira == nil {
		return nil
	}
	stations := make(map[string][]string, len(cfg.Jira.Projects))
	for _, p := range cfg.Jira.Projects {
		stations[p.Key] = slices.Collect(maps.Keys(p.Statuses))
	}
	return stations
}

func printDefinitionError(w io.Writer, folder string, err error) {
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) {
		fmt.Fprintln(w, err)
		return
	}
	for _, p := range problems {
		p.File = filepath.Join(folder, filepath.FromSlash(p.File))
		fmt.Fprintln(w, p)
	}
}
