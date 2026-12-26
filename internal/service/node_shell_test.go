package service

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestPodWaitReason(t *testing.T) {
	pod := &corev1.Pod{}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: "shell",
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
			Reason:  "ImagePullBackOff",
			Message: "busybox:1.36 not found",
		}},
	}}
	if got := podWaitReason(pod); got != "ImagePullBackOff: busybox:1.36 not found" {
		t.Fatalf("reason = %q", got)
	}
}

func TestBuildNodeShellPod(t *testing.T) {
	pod, err := BuildNodeShellPod("worker-a", "")
	if err != nil {
		t.Fatal(err)
	}
	if pod.Spec.NodeName != "worker-a" {
		t.Fatalf("node %s", pod.Spec.NodeName)
	}
	if pod.Namespace != "kube-system" || !pod.Spec.HostPID {
		t.Fatalf("pod spec %+v", pod.Spec)
	}
	c := pod.Spec.Containers[0]
	if c.Image != "busybox:1.36" || c.Command[0] != "sleep" {
		t.Fatalf("container %+v", c)
	}
	if c.SecurityContext == nil || c.SecurityContext.Privileged == nil || !*c.SecurityContext.Privileged {
		t.Fatal("expected privileged")
	}
	if _, err := BuildNodeShellPod(" ", ""); err == nil {
		t.Fatal("expected empty node error")
	}
	if _, err := BuildNodeShellPod("n", "bad image"); err == nil {
		t.Fatal("expected bad image error")
	}
}
