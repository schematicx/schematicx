package definition

import (
	"cmp"
	"maps"
	"slices"
)

// RouteOrder is the names of f's stations in the order a work item meets them: the stations with starts_on by name,
// then breadth-first along next (a map's targets by outcome name) and then spawns in listed order, and the stations
// no route reaches last, by name.
func (f Factory) RouteOrder() []string {
	byName := map[string]Station{}
	for _, s := range f.Stations {
		byName[s.Name] = s
	}
	seen := map[string]bool{}
	var order []string
	visit := func(name string) {
		if _, ok := byName[name]; ok && !seen[name] {
			seen[name] = true
			order = append(order, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		if byName[name].StartsOn.isSet() {
			visit(name)
		}
	}
	for i := 0; i < len(order); i++ {
		s := byName[order[i]]
		visit(s.Next.Station)
		for _, outcome := range slices.Sorted(maps.Keys(s.Next.Outcomes)) {
			visit(s.Next.Outcomes[outcome])
		}
		for _, spawn := range s.Spawns {
			visit(spawn)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		visit(name)
	}
	return order
}

func (on StartsOn) isSet() bool {
	return on.Label != "" || on.Schedule != "" || len(on.Repos) > 0 || on.Manual
}

// ByKey is factories sorted by key, in a new slice.
func ByKey(factories []Factory) []Factory {
	return slices.SortedFunc(slices.Values(factories), func(a, b Factory) int { return cmp.Compare(a.Key, b.Key) })
}
