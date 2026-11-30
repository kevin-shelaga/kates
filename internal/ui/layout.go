package ui

import (
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/kevin-shelaga/kates/internal/substrate"
)

// Box is one worker and the actors placed on it.
type Box struct {
	Key    string            // worker resource name
	Title  string            // "<pool> / <pod>"
	Worker *substrate.Worker // nil when workers could not be listed
	Actors []substrate.Actor // sorted by Ref.String()
}

// Floor is the structure the Floor screen renders.
type Floor struct {
	Boxes   []Box // sorted by Title
	Crashed []substrate.Actor
	Parked  []substrate.Actor // SUSPENDED and any other actor with nil Assignment that is not CRASHED
	Notice  string
}

// BuildFloor groups a view's actors by worker. A non-empty filter keeps only
// actors whose name contains it (case-insensitive); boxes are never removed.
func BuildFloor(v substrate.View, filter string) Floor {
	var f Floor
	filter = strings.ToLower(filter)
	byKey := map[string]*Box{}
	var order []string
	for i := range v.Workers.Items {
		w := v.Workers.Items[i]
		byKey[w.Name] = &Box{Key: w.Name, Title: w.Pool + " / " + w.Pod, Worker: &w}
		order = append(order, w.Name)
	}
	if len(v.Workers.Items) == 0 && substrate.KindOf(v.Workers.Err) == substrate.ErrPermission {
		f.Notice = "workers hidden: " + v.Workers.Err.Error()
	}
	for _, a := range v.Actors.Items {
		if a.State == substrate.StateCrashed {
			if matches(a, filter) {
				f.Crashed = append(f.Crashed, a)
			}
			continue
		}
		if a.Assignment == nil {
			if matches(a, filter) {
				f.Parked = append(f.Parked, a)
			}
			continue
		}
		key := a.Assignment.Worker
		b, ok := byKey[key]
		if !ok {
			b = &Box{Key: key, Title: a.Assignment.Pool + " / " + a.Assignment.Pod}
			byKey[key] = b
			order = append(order, key)
		}
		if matches(a, filter) {
			b.Actors = append(b.Actors, a)
		}
	}
	for _, k := range order {
		b := byKey[k]
		sortActors(b.Actors)
		f.Boxes = append(f.Boxes, *b)
	}
	sort.SliceStable(f.Boxes, func(i, j int) bool { return f.Boxes[i].Title < f.Boxes[j].Title })
	sortActors(f.Crashed)
	sortActors(f.Parked)
	return f
}

func matches(a substrate.Actor, lowerFilter string) bool {
	return lowerFilter == "" || strings.Contains(strings.ToLower(a.Name), lowerFilter)
}

func sortActors(as []substrate.Actor) {
	sort.Slice(as, func(i, j int) bool { return as[i].Ref.String() < as[j].Ref.String() })
}

// Density is how much detail a box shows per actor.
type Density int

const (
	DensityNames Density = iota
	DensityGlyphs
	DensityCounts
)

const maxNameCells = 12

// ChooseDensity picks the richest density whose cells flow into innerWidth × maxRows.
func ChooseDensity(actors []substrate.Actor, innerWidth, maxRows int) Density {
	if fits(len(actors), 2, innerWidth, maxRows) {
		// glyph-only fits; check whether names fit too (uniform cell width is the widest name).
		widest := 0
		for _, a := range actors {
			widest = max(widest, min(lipgloss.Width(a.Name), maxNameCells))
		}
		if fits(len(actors), 1+1+widest+2, innerWidth, maxRows) {
			return DensityNames
		}
		return DensityGlyphs
	}
	return DensityCounts
}

// fits reports whether n cells of the given width flow into the area.
func fits(n, cell, innerWidth, maxRows int) bool {
	if n == 0 {
		return true
	}
	if cell <= 0 || innerWidth < cell || maxRows <= 0 {
		return false
	}
	perRow := innerWidth / cell
	return (n+perRow-1)/perRow <= maxRows
}

// Order is the navigation order: boxes in order, then Crashed, then Parked.
func Order(f Floor) []substrate.Ref {
	var out []substrate.Ref
	for _, b := range f.Boxes {
		for _, a := range b.Actors {
			out = append(out, a.Ref)
		}
	}
	for _, a := range f.Crashed {
		out = append(out, a.Ref)
	}
	for _, a := range f.Parked {
		out = append(out, a.Ref)
	}
	return out
}
