package collect

import (
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/yeixio/thrum/collector/internal/health"
)

// maxDetail keeps a long message from the cluster to a readable line.
const maxDetail = 240

func oneLine(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > maxDetail {
		return strings.TrimSpace(string(r[:maxDetail-1])) + "…"
	}
	return string(r)
}

// since returns nil for a time the cluster did not fill in.
func since(t metav1.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func containerStatuses(p *corev1.Pod) []corev1.ContainerStatus {
	return append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...)
}

// failedAt is when a Failed pod's last container finished, or when the pod
// was created if no container ever ran.
func failedAt(p *corev1.Pod) time.Time {
	at := p.CreationTimestamp.Time
	for _, s := range p.Status.ContainerStatuses {
		if t := s.State.Terminated; t != nil && t.FinishedAt.After(at) {
			at = t.FinishedAt.Time
		}
	}
	return at
}

func exit(t *corev1.ContainerStateTerminated) string {
	if t.Reason != "" && t.Reason != "Error" {
		return fmt.Sprintf("%s, exit code %d", t.Reason, t.ExitCode)
	}
	return fmt.Sprintf("exit code %d", t.ExitCode)
}

func nodeNotReadyProblem(n *corev1.Node) health.Problem {
	p := health.Problem{Type: health.NodeNotReady, Name: n.Name}
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			p.Detail, p.Since = oneLine(c.Message), since(c.LastTransitionTime)
		}
	}
	return p
}

func nodePressureProblem(n *corev1.Node) health.Problem {
	p := health.Problem{Type: health.NodePressure, Name: n.Name}
	names := map[corev1.NodeConditionType]string{
		corev1.NodeMemoryPressure: "memory",
		corev1.NodeDiskPressure:   "disk space",
		corev1.NodePIDPressure:    "process IDs",
	}
	var low []string
	for _, c := range n.Status.Conditions {
		if name := names[c.Type]; name != "" && c.Status == corev1.ConditionTrue {
			low = append(low, name)
			if t := since(c.LastTransitionTime); t != nil && (p.Since == nil || t.Before(*p.Since)) {
				p.Since = t
			}
		}
	}
	p.Detail = "Running low on " + strings.Join(low, " and ") + "."
	return p
}

func deploymentProblem(d *appsv1.Deployment) health.Problem {
	p := health.Problem{
		Type: health.DeploymentUnavailable, Namespace: d.Namespace, Name: d.Name,
		Detail: fmt.Sprintf("%d of %d replicas available.", d.Status.AvailableReplicas, desiredReplicas(d)),
	}
	if deploymentStalled(d) {
		p.Detail += " The rollout has stalled."
	}
	for _, t := range []appsv1.DeploymentConditionType{appsv1.DeploymentAvailable, appsv1.DeploymentProgressing} {
		if c := deploymentCondition(d, t); c != nil && c.Status == corev1.ConditionFalse {
			p.Since = since(c.LastTransitionTime)
			break
		}
	}
	return p
}

func podCrashProblem(pod *corev1.Pod) health.Problem {
	p := health.Problem{Type: health.PodCrashLooping, Namespace: pod.Namespace, Name: pod.Name}
	for _, s := range containerStatuses(pod) {
		if s.State.Waiting == nil || s.State.Waiting.Reason != "CrashLoopBackOff" {
			continue
		}
		p.Detail = fmt.Sprintf("Container %s has restarted %d times", s.Name, s.RestartCount)
		if s.RestartCount == 1 {
			p.Detail = fmt.Sprintf("Container %s has restarted once", s.Name)
		}
		if t := s.LastTerminationState.Terminated; t != nil {
			p.Detail += " (" + exit(t) + ")"
		}
		p.Detail += "."
		break
	}
	return p
}

func podFailingProblem(pod *corev1.Pod) health.Problem {
	p := health.Problem{Type: health.PodFailing, Namespace: pod.Namespace, Name: pod.Name}
	if pod.Status.Phase == corev1.PodFailed {
		p.Since = since(metav1.NewTime(failedAt(pod)))
		if pod.Status.Message != "" {
			p.Detail = oneLine(pod.Status.Message)
			return p
		}
		for _, s := range containerStatuses(pod) {
			if t := s.State.Terminated; t != nil && t.ExitCode != 0 {
				p.Detail = fmt.Sprintf("Container %s failed (%s).", s.Name, exit(t))
				return p
			}
		}
		p.Detail = pod.Status.Reason
		return p
	}
	for _, s := range containerStatuses(pod) {
		if w := s.State.Waiting; w != nil && failingReasons[w.Reason] {
			p.Detail = fmt.Sprintf("Container %s: %s", s.Name, w.Reason)
			if w.Message != "" {
				p.Detail = oneLine(p.Detail + ". " + w.Message)
			}
			break
		}
	}
	return p
}

func podPendingProblem(pod *corev1.Pod) health.Problem {
	p := health.Problem{
		Type: health.PodPending, Namespace: pod.Namespace, Name: pod.Name,
		Since: since(pod.CreationTimestamp),
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			p.Detail = oneLine(c.Message)
			return p
		}
	}
	for _, s := range containerStatuses(pod) {
		if w := s.State.Waiting; w != nil && w.Reason != "" {
			p.Detail = fmt.Sprintf("Container %s: %s", s.Name, w.Reason)
			break
		}
	}
	return p
}
