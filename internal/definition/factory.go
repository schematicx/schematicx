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
	// Edge is factory.Edge.
	Edge = factory.Edge
)

// The factory constants under their old names.
const (
	MaxPriority              = factory.MaxPriority
	DefaultSubissueDoneLabel = factory.DefaultSubissueDoneLabel
	ProviderClaude           = factory.ProviderClaude
	ProviderCodex            = factory.ProviderCodex
	PersonApprover           = factory.PersonApprover
	EdgeNext                 = factory.EdgeNext
	EdgeSpawn                = factory.EdgeSpawn
	KindAgent                = factory.KindAgent
	KindWait                 = factory.KindWait
)

// The factory functions under their old names.
var (
	MergeStation = factory.MergeStation
	ByKey        = factory.ByKey
)
