package collect

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/yeixio/thrum/collector/internal/health"
)

func TestSnapshotNamesWhatIsWrong(t *testing.T) {
	began := metav1.NewTime(now.Add(-20 * time.Minute))

	down := node("down", false)
	down.Status.Conditions[0].Message = "Kubelet stopped\n posting node status."
	down.Status.Conditions[0].LastTransitionTime = began

	crash := pod("app", "crash", corev1.PodRunning, time.Hour, "CrashLoopBackOff", 14)
	crash.Status.ContainerStatuses[0].LastTerminationState.Terminated =
		&corev1.ContainerStateTerminated{ExitCode: 137, Reason: "OOMKilled"}

	image := pod("app", "image", corev1.PodPending, time.Hour, "ImagePullBackOff", 0)
	image.Status.ContainerStatuses[0].State.Waiting.Message = strings.Repeat("long ", 100)

	stuck := pod("app", "stuck", corev1.PodPending, time.Hour, "", 0)
	stuck.Status.Conditions = []corev1.PodCondition{{
		Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "0/3 nodes are available.",
	}}

	failed := pod("app", "failed", corev1.PodFailed, time.Hour, "", 0)
	failed.Status.ContainerStatuses[0].State.Terminated =
		&corev1.ContainerStateTerminated{ExitCode: 2, Reason: "Error", FinishedAt: metav1.NewTime(now.Add(-time.Minute))}

	c, _, ctx := start(t, Options{ExcludeNamespaces: []string{"sandbox"}},
		node("ok", true), node("full", true, corev1.NodeMemoryPressure, corev1.NodeDiskPressure), down,
		crash, image, stuck, failed,
		pod("app", "ok", corev1.PodRunning, time.Hour, "", 0),
		pod("sandbox", "crash", corev1.PodRunning, time.Hour, "CrashLoopBackOff", 3),
		deployment("app", "web", 3, false, true),
	)
	s, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]health.Problem{}
	for _, p := range s.Problems {
		got[string(p.Type)+" "+p.Namespace+"/"+p.Name] = p
	}
	want := map[string]string{
		"nodeNotReady /down":            "Kubelet stopped posting node status.",
		"nodePressure /full":            "Running low on memory and disk space.",
		"podCrashLooping app/crash":     "Container main has restarted 14 times (OOMKilled, exit code 137).",
		"podPending app/stuck":          "0/3 nodes are available.",
		"podFailing app/failed":         "Container main failed (exit code 2).",
		"deploymentUnavailable app/web": "0 of 3 replicas available. The rollout has stalled.",
	}
	if len(got) != len(want)+1 {
		t.Errorf("got %d problems: %+v", len(got), s.Problems)
	}
	for k, detail := range want {
		if got[k].Detail != detail {
			t.Errorf("%s: %q, want %q", k, got[k].Detail, detail)
		}
	}
	img := got["podFailing app/image"].Detail
	if !strings.HasPrefix(img, "Container main: ImagePullBackOff. long") || len([]rune(img)) > maxDetail {
		t.Errorf("image: %q", img)
	}
	if at := got["nodeNotReady /down"].Since; at == nil || !at.Equal(began.Time) {
		t.Errorf("node since %v", at)
	}
	if at := got["podCrashLooping app/crash"].Since; at != nil {
		t.Errorf("crash since %v, want unknown", at)
	}
}
