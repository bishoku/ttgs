package api

import (
	"crypto/sha256"
	"net/http"
	"path/filepath"
	"slices"
	"bytes"
	"ttgs/internal/engine"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

const maxColocationTraces = 2000

func (a *App) colocation(r *http.Request) (any, error) {
	j, err := a.complete(r.PathValue("id"), "dataset")
	if err != nil {
		return nil, err
	}
	var req engine.ColocationRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	dir := a.dir(j.ID)
	var index Index
	if err := store.Read(filepath.Join(dir, "index.json"), &index); err != nil {
		return nil, err
	}
	var manifest tempo.Manifest
	if err := store.Read(filepath.Join(dir, "manifest.json"), &manifest); err != nil {
		return nil, err
	}

	okEntries := make([]tempo.Entry, 0, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		if entry.State == "ok" {
			okEntries = append(okEntries, entry)
		}
	}
	totalEligible := 0
	var cases []engine.TraceCase
	if len(okEntries) <= maxColocationTraces {
		cases = make([]engine.TraceCase, 0, len(okEntries))
		for _, entry := range okEntries {
			var x Artifact
			if err := store.Read(filepath.Join(dir, "compiled", entry.ID+".json.gz"), &x); err != nil {
				return nil, err
			}
			x.refreshResponseModel(Version)
			if x.DAG.Reason == "" {
				totalEligible++
				w := entry.Weight
				if w <= 0 {
					w = 1
				}
				cases = append(cases, engine.TraceCase{Record: x.Record, DAG: x.DAG, Weight: w})
			}
		}
	} else {
		// Deterministic hash order over eligible sample up to maxColocationTraces.
		type rankedEntry struct {
			entry tempo.Entry
			hash  [sha256.Size]byte
		}
		ranked := make([]rankedEntry, len(okEntries))
		for i, entry := range okEntries {
			ranked[i] = rankedEntry{entry: entry, hash: sha256.Sum256([]byte(entry.ID))}
		}
		slices.SortFunc(ranked, func(a, b rankedEntry) int { return bytes.Compare(a.hash[:], b.hash[:]) })
		scale := float64(len(okEntries)) / float64(maxColocationTraces)
		cases = make([]engine.TraceCase, 0, maxColocationTraces)
		for _, item := range ranked {
			var x Artifact
			if err := store.Read(filepath.Join(dir, "compiled", item.entry.ID+".json.gz"), &x); err != nil {
				return nil, err
			}
			x.refreshResponseModel(Version)
			if x.DAG.Reason != "" {
				continue
			}
			totalEligible++
			if len(cases) < maxColocationTraces {
				w := item.entry.Weight
				if w <= 0 {
					w = 1
				}
				cases = append(cases, engine.TraceCase{Record: x.Record, DAG: x.DAG, Weight: w * scale})
			}
		}
	}

	plan, err := engine.RecommendColocation(req, index.Edges, index.Nodes, cases)
	if err != nil {
		return nil, fail(400, err.Error())
	}
	plan.TotalEligible = totalEligible
	return plan, nil
}
