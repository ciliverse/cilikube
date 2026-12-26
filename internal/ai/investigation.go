package ai

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

// An explicit target is separate from the prompt. No assistant text, log line,
// annotation or event message can choose an object, link or change to apply.
type InvestigationTarget struct {
	Kind      string    `json:"kind"`
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	UID       types.UID `json:"uid,omitempty"`
}

var targetUID = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

func (t InvestigationTarget) valid(ns string) bool {
	return (t.Kind == "Deployment" || t.Kind == "Pod") &&
		t.Namespace == ns && len(validation.IsDNS1123Label(t.Namespace)) == 0 &&
		len(validation.IsDNS1123Subdomain(t.Name)) == 0 && (t.UID == "" || targetUID.MatchString(string(t.UID)))
}

type finding struct {
	ID         string              `json:"id"`
	Source     string              `json:"source"`
	State      string              `json:"state"`
	Incomplete bool                `json:"incomplete,omitempty"`
	Target     InvestigationTarget `json:"target"`
	From       *time.Time          `json:"from,omitempty"`
	At         time.Time           `json:"at"`
	Summary    string              `json:"summary"`
	Container  string              `json:"container,omitempty"`
	Previous   bool                `json:"previous,omitempty"`
}

// A sampling limit constrains coverage, but does not invalidate a warning
// already observed in the sample. Keep it eligible for the cited summary.
func (f *finding) markIncomplete(note string) {
	f.Incomplete = true
	if f.State != "warning" {
		f.State = "partial"
	}
	f.Summary += note
}

type investigation struct {
	ClusterID string              `json:"clusterId"`
	Target    InvestigationTarget `json:"target"`
	Version   string              `json:"version,omitempty"`
	Findings  []finding           `json:"findings"`
	Review    bool                `json:"reviewHistory,omitempty"`
	GitOps    string              `json:"gitOps,omitempty"`
	podReason string
}

func (r *investigation) add(t InvestigationTarget, source, state, summary string) *finding {
	r.Findings = append(r.Findings, finding{
		ID: fmt.Sprintf("E%d", len(r.Findings)+1), Target: t, Source: source, State: state, Summary: summary, At: time.Now().UTC(),
	})
	return &r.Findings[len(r.Findings)-1]
}

func (r *investigation) addSample(t InvestigationTarget, source, state, summary string, end time.Time) *finding {
	f := r.add(t, source, state, summary)
	start := end.Add(-investigationWindow)
	f.From, f.At = &start, end
	return f
}

func local(zh bool, chinese, english string, values ...any) string {
	if zh {
		return fmt.Sprintf(chinese, values...)
	}
	return fmt.Sprintf(english, values...)
}

func sourceUnavailable(err error, zh bool) string {
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return local(zh, "无权读取此来源。", "Permission denied for this source.")
	case apierrors.IsNotFound(err):
		return local(zh, "找不到该对象或接口。", "Object or API not found.")
	default:
		return local(zh, "读取失败，无法判断。", "Source unavailable. No conclusion can be drawn.")
	}
}

const investigationWindow = 30 * time.Minute

func investigate(ctx context.Context, cs kubernetes.Interface, req *ChatRequest) investigation {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	t := *req.Investigate
	r := investigation{ClusterID: req.ClusterID, Target: t}
	zh := isZh(req.Language)
	var obj metav1.Object
	var dep *appsv1.Deployment
	var pod *corev1.Pod
	var err error
	if t.Kind == "Deployment" {
		dep, err = cs.AppsV1().Deployments(t.Namespace).Get(ctx, t.Name, metav1.GetOptions{})
		obj = dep
	} else {
		pod, err = cs.CoreV1().Pods(t.Namespace).Get(ctx, t.Name, metav1.GetOptions{})
		obj = pod
	}
	if err != nil {
		r.add(t, "status", "unavailable", sourceUnavailable(err, zh))
		return r
	}
	if obj.GetUID() == "" || (t.UID != "" && t.UID != obj.GetUID()) ||
		obj.GetName() != t.Name || obj.GetNamespace() != t.Namespace {
		r.add(t, "status", "changed", local(zh, "对象身份已变化或无法核实，请从最新详情重新调查。", "Object identity changed or could not be verified. Start again from the current details."))
		return r
	}
	t.UID = obj.GetUID()
	r.Target, r.Version = t, obj.GetResourceVersion()
	if dep != nil {
		r.deploymentStatus(dep, zh)
		pod = r.relatedPods(ctx, cs, dep, zh)
	} else {
		r.podStatus(pod, zh)
	}
	r.warningSample(ctx, cs, t, zh)
	if pod != nil {
		pt := podTarget(pod)
		if dep != nil {
			r.podStatus(pod, zh)
			r.warningSample(ctx, cs, pt, zh)
		}
		r.logSample(ctx, cs, pod, zh)
	}
	return r
}

func (r *investigation) deploymentStatus(d *appsv1.Deployment, zh bool) {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	s := d.Status
	state := "ok"
	summary := local(zh, "就绪 %d/%d，可用 %d，已更新 %d。", "Ready %d/%d, available %d, updated %d.", s.ReadyReplicas, want, s.AvailableReplicas, s.UpdatedReplicas)
	switch {
	case d.DeletionTimestamp != nil || d.Spec.Paused:
		state = "partial"
		summary += local(zh, " 发布已暂停或对象正在删除。", " Rollout paused or deletion in progress.")
	case s.ObservedGeneration < d.Generation || s.ObservedGeneration == 0:
		state = "partial"
		summary = local(zh, "控制器尚未确认当前版本，期望 %d 个副本。无法确认发布结果。", "The controller has not observed this generation. Readiness of %d desired replicas is unknown.", want)
	case s.UnavailableReplicas > 0 || s.ReadyReplicas < want || s.AvailableReplicas < want || s.UpdatedReplicas < want:
		state = "warning"
	case s.Replicas > want || s.UpdatedReplicas > want || s.ReadyReplicas > want || s.AvailableReplicas > want:
		state = "partial"
		summary += local(zh, " 仍有额外副本，发布尚未收敛。", " Extra replicas are still present. The rollout has not settled.")
	}
	if s.ObservedGeneration >= d.Generation && s.ObservedGeneration != 0 && !d.Spec.Paused && d.DeletionTimestamp == nil {
		for _, c := range s.Conditions {
			switch {
			case c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse:
				state = "warning"
				if c.Reason == "ProgressDeadlineExceeded" {
					summary += local(zh, " 发布超过进度期限。", " Rollout exceeded its progress deadline.")
				} else {
					summary += local(zh, " 发布进度受阻。", " Rollout progress is blocked.")
				}
			case c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue:
				state = "warning"
				summary += local(zh, " 控制器报告副本操作失败。", " The controller reported a replica failure.")
			}
		}
	}
	r.add(r.Target, "status", state, summary)
	app, _, _ := strings.Cut(d.Annotations["argocd.argoproj.io/tracking-id"], ":")
	if app == "" {
		app = d.Labels["argocd.argoproj.io/instance"]
	}
	if app == "" && d.Annotations["argocd.argoproj.io/tracking-id"] != "" {
		app = "*"
	}
	if app != "" {
		if len(validation.IsDNS1123Subdomain(app)) == 0 {
			r.GitOps = app
		} else {
			r.GitOps = "*"
		}
	}
	// A comparison is useful while waiting, but an absent controller is
	// never evidence that a retained revision will fix the rollout.
	r.Review = state != "ok" && app == "" && !d.Spec.Paused && d.DeletionTimestamp == nil && r.Version != ""
}

func podTarget(p *corev1.Pod) InvestigationTarget {
	return InvestigationTarget{Kind: "Pod", Namespace: p.Namespace, Name: p.Name, UID: p.UID}
}

func (r *investigation) podStatus(p *corev1.Pod, zh bool) {
	reason, _, bad := podIssue(p)
	var restarts int64
	for _, list := range [][]corev1.ContainerStatus{p.Status.InitContainerStatuses, p.Status.ContainerStatuses} {
		for _, c := range list {
			restarts += int64(c.RestartCount)
		}
	}
	ready := false
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			ready = c.Status == corev1.ConditionTrue
		}
	}
	state := "ok"
	if bad {
		state = "warning"
		r.podReason = reason
	} else if p.Status.Phase == "" {
		state = "partial"
		reason = local(zh, "尚无状态", "No status yet")
	} else {
		reason = string(p.Status.Phase)
		if !ready && p.Status.Phase != corev1.PodSucceeded {
			state = "partial"
			reason += local(zh, " / 尚无就绪信息", " / Readiness unknown")
		}
	}
	// Exclude termination messages and arbitrary container output.
	if len(validation.IsQualifiedName(reason)) > 0 && bad {
		reason = local(zh, "容器异常", "Container issue")
	}
	r.add(podTarget(p), "status", state, local(zh, "%s，累计重启 %d 次。", "%s, %d total restarts.", reason, restarts))
}

// Only a controller UID chain establishes ownership. A matching label alone
// must never cause log sampling on another workload.
func (r *investigation) relatedPods(ctx context.Context, cs kubernetes.Interface, d *appsv1.Deployment, zh bool) *corev1.Pod {
	selector, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
	if err != nil || selector.Empty() {
		r.add(r.Target, "pods", "unavailable", local(zh, "缺少有效的 Pod 选择器。", "Missing a valid pod selector."))
		return nil
	}
	opts := metav1.ListOptions{LabelSelector: selector.String(), Limit: 200}
	sets, err := cs.AppsV1().ReplicaSets(d.Namespace).List(ctx, opts)
	if err != nil {
		r.add(r.Target, "pods", "unavailable", sourceUnavailable(err, zh))
		return nil
	}
	owned := make(map[types.UID]string)
	for i := range sets.Items {
		rs := &sets.Items[i]
		c := metav1.GetControllerOf(rs)
		if c != nil && c.Kind == "Deployment" && c.Name == d.Name && c.UID == d.UID && rs.UID != "" && rs.Namespace == d.Namespace {
			owned[rs.UID] = rs.Name
		}
	}
	if len(owned) == 0 {
		f := r.add(r.Target, "pods", "empty", local(zh, "样本中没有归属已核实的 ReplicaSet，未读取 Pod 日志。", "No verified ReplicaSet in the sample. Pod logs were skipped."))
		if sets.Continue != "" {
			f.markIncomplete(local(zh, " 仅检查首批 ReplicaSet。", " Only the first page of ReplicaSets was checked."))
		}
		return nil
	}
	pods, err := cs.CoreV1().Pods(d.Namespace).List(ctx, opts)
	if err != nil {
		r.add(r.Target, "pods", "unavailable", sourceUnavailable(err, zh))
		return nil
	}
	n, issues, best := 0, 0, -1
	var sample *corev1.Pod
	for i := range pods.Items {
		p := &pods.Items[i]
		c := metav1.GetControllerOf(p)
		if c == nil || c.Kind != "ReplicaSet" || c.Name == "" || owned[c.UID] != c.Name || p.UID == "" || p.Namespace != d.Namespace {
			continue
		}
		n++
		if _, _, bad := podIssue(p); bad {
			issues++
			if p.DeletionTimestamp != nil {
				continue
			}
			// Prefer a container with an actual failed run to a Pending Pod
			// which cannot have produced logs yet.
			_, _, priority := logTarget(p)
			if priority > best {
				sample, best = p, priority
			}
		}
	}
	summary := local(zh, "已核实 %d 个关联 Pod，%d 个出现等待、失败、未就绪或调度异常。", "Verified %d owned pods. %d show waiting, failure, readiness or scheduling issues.", n, issues)
	state := "ok"
	if issues > 0 {
		state = "warning"
	} else if n == 0 {
		state = "empty"
	}
	if sample == nil {
		summary += local(zh, " 未抽取日志。", " No logs sampled.")
	}
	f := r.add(r.Target, "pods", state, summary)
	if sets.Continue != "" || pods.Continue != "" {
		f.markIncomplete(local(zh, " 仅检查首批样本。", " First page only."))
	}
	return sample
}

func (r *investigation) warningSample(ctx context.Context, cs kubernetes.Interface, t InvestigationTarget, zh bool) {
	page, err := cs.CoreV1().Events(t.Namespace).List(ctx, metav1.ListOptions{
		Limit: 200, FieldSelector: fields.OneTermEqualSelector("involvedObject.uid", string(t.UID)).String(),
	})
	end := time.Now().UTC()
	if err != nil {
		r.addSample(t, "events", "unavailable", sourceUnavailable(err, zh), end)
		return
	}
	var recent []corev1.Event
	incomplete := page.Continue != ""
	for _, e := range warningEvents(page.Items) {
		ref := e.InvolvedObject
		if ref.Namespace != t.Namespace || ref.UID != t.UID || ref.Name != t.Name || ref.Kind != t.Kind {
			continue
		}
		when := eventTime(e)
		if when.IsZero() || when.After(end) {
			incomplete = true
			continue
		}
		if !when.Before(end.Add(-investigationWindow)) {
			recent = append(recent, e)
		}
	}
	state := "empty"
	summary := local(zh, "样本中未发现近期 Warning 或 Error。", "No recent Warning or Error in this sample.")
	if len(recent) != 0 {
		state = "warning"
		reason := recent[0].Reason
		if len(validation.IsQualifiedName(reason)) != 0 {
			reason = "Warning"
		}
		summary = local(zh, "发现 %d 条告警记录，最近一条为 %s（%s UTC）。", "Found %d warning records. Latest was %s (%s UTC).",
			len(recent), reason, eventTime(recent[0]).UTC().Format("15:04:05"))
	}
	f := r.addSample(t, "events", state, summary, end)
	if incomplete {
		f.markIncomplete(local(zh, " 事件分页或时间信息不完整。", " Event page or timestamps incomplete."))
	}
}

func logTarget(p *corev1.Pod) (container string, previous bool, priority int) {
	if c, _, _ := problemContainer(p); c != nil {
		if c.State.Terminated != nil {
			return c.Name, false, 3
		}
		if c.LastTerminationState.Terminated != nil {
			return c.Name, true, 3
		}
		return c.Name, false, 1
	}
	for _, c := range p.Status.ContainerStatuses {
		if !c.Ready && c.State.Running != nil {
			return c.Name, false, 2
		}
	}
	if len(p.Spec.Containers) == 0 {
		return "", false, 0
	}
	return p.Spec.Containers[0].Name, false, 0
}

// A restart can replace "previous" even while the Pod UID stays the same.
func logInstance(p *corev1.Pod, name string, previous bool) (int32, string) {
	for _, group := range [][]corev1.ContainerStatus{p.Status.InitContainerStatuses, p.Status.ContainerStatuses} {
		for _, c := range group {
			if c.Name == name {
				if previous && c.LastTerminationState.Terminated != nil {
					return c.RestartCount, c.LastTerminationState.Terminated.ContainerID
				}
				return c.RestartCount, c.ContainerID
			}
		}
	}
	return -1, ""
}

// Read one bounded sample. Return counts only, even to a configured provider.
// Check the pod identity again after the name-based log request since pods can
// be replaced between calls.
func (r *investigation) logSample(ctx context.Context, cs kubernetes.Interface, pod *corev1.Pod, zh bool) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	t := podTarget(pod)
	end := time.Now().UTC().Truncate(time.Second)
	if pod.DeletionTimestamp != nil || len(pod.Spec.Containers) == 0 {
		r.addSample(t, "logs", "unavailable", local(zh, "Pod 正在删除或没有可用容器。", "Pod is terminating or has no available container."), end)
		return
	}
	container, previous, _ := logTarget(pod)
	restarts, instance := logInstance(pod, container, previous)
	sampledContainer := container
	tail, size := int64(80), int64(16*1024)
	from := metav1.NewTime(end.Add(-investigationWindow))
	pods := cs.CoreV1().Pods(t.Namespace)
	req := pods.GetLogs(pod.Name, &corev1.PodLogOptions{
		Container: container, TailLines: &tail, LimitBytes: &size, SinceTime: &from, Previous: previous,
	})
	stream, err := req.Stream(ctx)
	if err != nil {
		r.addSample(t, "logs", "unavailable", sourceUnavailable(err, zh), end)
		return
	}
	sample, err := io.ReadAll(io.LimitReader(stream, size))
	stream.Close()
	if err != nil {
		r.addSample(t, "logs", "unavailable", sourceUnavailable(err, zh), end)
		return
	}
	current, err := pods.Get(ctx, t.Name, metav1.GetOptions{})
	if err != nil || current.UID != t.UID || current.Name != t.Name || current.Namespace != t.Namespace {
		r.addSample(t, "logs", "changed", local(zh, "无法再次核实 Pod 身份，已丢弃样本。", "Pod identity could not be reverified. Sample discarded."), end)
		return
	}
	if count, id := logInstance(current, container, previous); count != restarts || id != instance {
		r.addSample(t, "logs", "changed", local(zh, "采样期间容器实例有变化，已丢弃样本。", "The container instance changed during sampling. Sample discarded."), end)
		return
	}
	// Enforce the line limit locally too, even if an upstream ignores tailLines.
	rows := strings.Split(strings.TrimSuffix(string(sample), "\n"), "\n")
	limited := int64(len(sample)) == size || int64(len(rows)) >= tail
	if int64(len(rows)) > tail {
		rows = rows[len(rows)-int(tail):]
	}
	state, lines, hits := "ok", 0, 0
	for _, line := range rows {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines++
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") || strings.Contains(lower, "fatal") || strings.Contains(lower, "panic") {
			hits++
		}
	}
	if lines == 0 {
		state = "empty"
	} else if hits > 0 {
		state = "warning"
	}
	if previous {
		container += local(zh, "（上次运行）", " (previous)")
	}
	summary := local(zh, "%s 抽样 %d 行，%d 行包含 error、fatal 或 panic。", "%s sampled %d lines. %d contained error, fatal or panic.", container, lines, hits)
	f := r.addSample(t, "logs", state, summary, end)
	if limited {
		f.markIncomplete(local(zh, " 已达采样上限。", " Sample limit reached."))
	}
	f.Container, f.Previous = sampledContainer, previous
}

func (r investigation) summary(zh bool) string {
	if r.Version == "" {
		return local(zh, "[E1] 未能核实目标，已停止调查。", "[E1] Target could not be verified. Investigation stopped.")
	}
	if r.GitOps != "" {
		return local(zh, "[E1] 检测到 Argo CD 标记。请优先核对 Git 中的期望配置。", "[E1] Argo CD tracking detected. Check the desired configuration in Git first.")
	}
	var warnings []string
	for _, f := range r.Findings {
		if f.State == "warning" {
			warnings = append(warnings, "["+f.ID+"]")
		}
	}
	if len(warnings) > 0 {
		refs := strings.Join(warnings, " ")
		switch r.podReason {
		case "CrashLoopBackOff", "Error":
			return local(zh, "%s 先核对容器上次退出码、重启前的日志和探针事件。", "%s Check the last exit code, logs before the restart and probe events.", refs)
		case "OOMKilled":
			return local(zh, "%s 核对容器内存上限、重启前的用量和节点内存压力。", "%s Compare the memory limit, usage before the restart and node memory pressure.", refs)
		case "ErrImagePull", "ImagePullBackOff", "InvalidImageName":
			return local(zh, "%s 核对镜像地址、标签和拉取凭据的引用，查看拉取失败事件。", "%s Check the image, tag, pull secret references and pull failure events.", refs)
		case "Unschedulable":
			return local(zh, "%s 先查看调度事件，再核对资源请求、节点亲和性和污点容忍。", "%s Check scheduling events, resource requests, node affinity and tolerations.", refs)
		case "NotReady":
			return local(zh, "%s 核对就绪探针的端口、路径和最近失败事件。", "%s Check the readiness probe port, path and recent failure events.", refs)
		}
		return local(zh, "%s 建议先核对这些异常信号，结合近期发布排查原因。", "%s Check these warning signals against recent rollouts first.", refs)
	}
	if r.Review {
		return local(zh, "[E1] 发布结果待核实。可比较历史模板，先确认控制器是否正常。", "[E1] Rollout not confirmed. Check the controller and compare retained templates.")
	}
	return local(zh, "[E1] 已读取当前状态。请结合下方样本核对，缺少数据的项目仍需排查。", "[E1] Current status collected. Check the samples below and follow up on any missing data.")
}
