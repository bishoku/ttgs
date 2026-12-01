package engine

import "slices"

// PathImpact explains the root duration change for one trace. Contributions
// describe the chosen scenario path; equal longest paths can differ by span.
type PathImpact struct {
	RootDeltaNS, MatchedRTTNS, PathAddedNS, PathHeadroomNS int64
	PathChanged, BaselineHasTies, ScenarioHasTies          bool
	Contributions                                          []PathCharge
}

type PathCharge struct {
	Invocation string
	Rule       int
	AddedNS    int64
}

func hasPathTie(r Replay) bool {
	for _, node := range r.Path {
		if len(r.Ties[node]) != 0 {
			return true
		}
	}
	return false
}

func ExplainPathImpact(d DAG, o Outcome) PathImpact {
	result := PathImpact{
		RootDeltaNS:     o.Simulated.NS - o.Baseline.NS,
		PathChanged:     !slices.Equal(o.Baseline.Path, o.Simulated.Path),
		BaselineHasTies: hasPathTie(o.Baseline),
		ScenarioHasTies: hasPathTie(o.Simulated),
		Contributions:   []PathCharge{},
	}
	for _, match := range o.Applied {
		result.MatchedRTTNS += match.NS
	}
	var baselineOnPath, previousFinish int64
	contributionByID := make(map[string]int)
	for _, id := range o.Simulated.Path {
		node := d.Nodes[id]
		baselineOnPath += node.NS
		finish := o.Simulated.Finish[id]
		added := finish - previousFinish - node.NS
		previousFinish = finish
		if added == 0 {
			continue
		}
		result.PathAddedNS += added
		i, ok := contributionByID[node.Charge]
		if !ok {
			i = len(result.Contributions)
			contributionByID[node.Charge] = i
			result.Contributions = append(result.Contributions, PathCharge{Invocation: node.Charge, Rule: o.Applied[node.Charge].Rule})
		}
		result.Contributions[i].AddedNS += added
	}
	result.PathHeadroomNS = o.Baseline.NS - baselineOnPath
	return result
}
