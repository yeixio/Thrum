package health

import "testing"

func TestProblemsAreOrderedBySeverity(t *testing.T) {
	s := healthy()
	s.APIReachable = false
	s.Problems = []Problem{
		{Type: PodPending, Namespace: "b", Name: "x"},
		{Type: PodCrashLooping, Namespace: "b", Name: "x"},
		{Type: PodCrashLooping, Namespace: "a", Name: "y"},
		{Type: NodeNotReady, Name: "n"},
	}
	var got []string
	for _, p := range Problems(s, Evaluate(s, DefaultConfig())) {
		got = append(got, string(p.Type)+":"+p.Namespace+"/"+p.Name)
	}
	want := []string{"apiUnreachable:/", "nodeNotReady:/n", "podCrashLooping:a/y", "podCrashLooping:b/x", "podPending:b/x"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %s, want %s", i, got[i], want[i])
		}
	}
	if s.Problems[0].Type != PodPending {
		t.Error("the snapshot was changed")
	}
}

func TestSlowAPIIsNamedOnlyWhenItMatters(t *testing.T) {
	for ms, want := range map[float64]int{100: 0, 300: 0, 1500: 1} {
		s := healthy()
		s.APILatencyMS = ms
		if got := Problems(s, Evaluate(s, DefaultConfig())); len(got) != want {
			t.Errorf("%v ms: %+v", ms, got)
		}
	}
}
