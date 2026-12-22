package health

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// ProblemType says what kind of trouble a Problem is.
type ProblemType string

const (
	APIUnreachable        ProblemType = "apiUnreachable"
	NodeNotReady          ProblemType = "nodeNotReady"
	DeploymentUnavailable ProblemType = "deploymentUnavailable"
	PodCrashLooping       ProblemType = "podCrashLooping"
	PodFailing            ProblemType = "podFailing"
	PodPending            ProblemType = "podPending"
	NodePressure          ProblemType = "nodePressure"
	APISlow               ProblemType = "apiSlow"
)

// problemOrder lists the most serious problems first.
var problemOrder = []ProblemType{
	APIUnreachable, NodeNotReady, DeploymentUnavailable, PodCrashLooping,
	PodFailing, PodPending, NodePressure, APISlow,
}

// Problem names one thing that is wrong. The counts in a Snapshot decide
// the health score. Problems explain it.
type Problem struct {
	Type      ProblemType `json:"type"`
	Namespace string      `json:"namespace,omitempty"`
	// Name of the pod, deployment or node. Empty for the API server.
	Name string `json:"name,omitempty"`
	// Detail is one line on why, in the cluster's own words where it has any.
	Detail string `json:"detail,omitempty"`
	// Since is when it began, or nil if nobody knows.
	Since *time.Time `json:"since,omitempty"`
}

// apiSlowAt is the latency severity from which a slow API server is worth
// naming. Below it the score moves by a few points at most.
const apiSlowAt = 0.1

// Problems returns everything wrong in the snapshot, the most serious first.
func Problems(s Snapshot, st State) []Problem {
	out := slices.Clone(s.Problems)
	if !s.APIReachable {
		out = append(out, Problem{Type: APIUnreachable, Detail: "It did not answer."})
	} else if st.Conditions.APILatency >= apiSlowAt {
		out = append(out, Problem{Type: APISlow, Detail: fmt.Sprintf("It took %.1f seconds to answer.", s.APILatencyMS/1000)})
	}
	slices.SortFunc(out, func(a, b Problem) int {
		if d := slices.Index(problemOrder, a.Type) - slices.Index(problemOrder, b.Type); d != 0 {
			return d
		}
		if d := strings.Compare(a.Namespace, b.Namespace); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}
