package definition

import "github.com/schematicx/schematicx/internal/factory"

// The factory types under their old names, so callers of definition need no change while they move to factory.
type (
	// Definition is factory.Definition.
	Definition = factory.Definition
	// Factory is factory.Factory.
	Factory = factory.Factory
	// Station is factory.Station.
	Station = factory.Station
	// Skip is factory.Skip.
	Skip = factory.Skip
	// StartsOn is factory.StartsOn.
	StartsOn = factory.StartsOn
	// Tool is factory.Tool.
	Tool = factory.Tool
	// ToolSettings is factory.ToolSettings.
	ToolSettings = factory.ToolSettings
	// Next is factory.Next.
	Next = factory.Next
	// Requires is factory.Requires.
	Requires = factory.Requires
)

// The factory constants under their old names.
const (
	DefaultSubissueDoneLabel = factory.DefaultSubissueDoneLabel
	ProviderClaude           = factory.ProviderClaude
	ProviderCodex            = factory.ProviderCodex
	PersonApprover           = factory.PersonApprover
)

// MergeStation is factory.MergeStation under its old name.
var MergeStation = factory.MergeStation
