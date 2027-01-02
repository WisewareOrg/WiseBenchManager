package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

// layers compares the layers of a past build, for each of its products, with those of the build of that product before it.
func (s *Store) layers(ctx context.Context, build repository.DetailOfBuildRow) ([]boundary.ProductLayers, error) {
	var more rest
	now, damaged := layersOf(build.Layers)
	stored, err := s.queries.BuildsBefore(ctx, repository.BuildsBeforeParams{Project: build.Project, Machine: build.Machine, Build: build.ID})
	err = errors.Join(err, damaged, json.Unmarshal(build.Rest, &more))
	before := map[string]repository.BuildsBeforeRow{}
	for _, b := range stored {
		before[b.Name] = b
	}
	out := []boundary.ProductLayers{}
	for _, p := range more.Products {
		of := boundary.ProductLayers{Product: p.Name}
		if now != nil {
			of.Count = new(len(now))
		}
		if b, there := before[p.Name]; there {
			was, damaged := layersOf(b.Layers)
			err = errors.Join(err, damaged)
			of.Since = &boundary.BuildPlace{Job: b.Job, Run: called(b.Number, b.Older, b.RunStarted), Part: b.Key}
			of.Changes = relayered(was, now)
		}
		out = append(out, of)
	}
	return out, err
}

// layersOf reads what is stored of the layers of a build; nil when they were not recorded.
func layersOf(stored []byte) (map[string]string, error) {
	if stored == nil {
		return nil, nil
	}
	var out map[string]string
	err := json.Unmarshal(stored, &out)
	return out, err
}

// relayered are the layers in which two builds differ, by name; nil when those of one of them are not known.
func relayered(was, now map[string]string) []boundary.LayerChange {
	if was == nil || now == nil {
		return nil
	}
	out := []boundary.LayerChange{}
	for layer, revision := range now {
		before, there := was[layer]
		if !there {
			out = append(out, boundary.LayerChange{Layer: layer, Now: &revision})
		} else if before != revision {
			out = append(out, boundary.LayerChange{Layer: layer, Was: &before, Now: &revision})
		}
	}
	for layer, revision := range was {
		if _, there := now[layer]; !there {
			out = append(out, boundary.LayerChange{Layer: layer, Was: &revision})
		}
	}
	slices.SortFunc(out, func(a, b boundary.LayerChange) int { return cmp.Compare(a.Layer, b.Layer) })
	return out
}
