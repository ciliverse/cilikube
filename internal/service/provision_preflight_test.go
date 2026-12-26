package service

import (
	"errors"
	"strings"
	"testing"
)

func reportItem(t *testing.T, report *PreflightReport, key string) PreflightCheck {
	t.Helper()
	if report != nil {
		for _, c := range report.Items {
			if c.Key == key {
				return c
			}
		}
	}
	t.Fatalf("missing preflight check %q", key)
	return PreflightCheck{}
}

func TestPreflightDistinguishesBlockedUnverifiedAndSkipped(t *testing.T) {
	facts, err := parseFacts("os=ubuntu\nuid=invalid\narch=x86_64\ninodes_free=0\ninit_system=systemd\nipv4_forward=0\nbridge_filter=1\nports_busy=6443\n")
	if err != nil {
		t.Fatal(err)
	}
	spec := singleSpec()
	rep := preflightReport(facts, "control-plane", true, spec, nil)
	for key, status := range map[string]string{"privilege": "fail", "inodes": "fail", "init_system": "pass", "ipv4_forward": "warn", "bridge_filter": "pass", "ports": "fail", "package_version": "unknown"} {
		if c := reportItem(t, &rep, key); c.Status != status {
			t.Errorf("%s=%+v", key, c)
		}
	}
	if cp := reportItem(t, &rep, "ports"); !strings.Contains(cp.Expected, "6443") {
		t.Fatalf("ports: %+v", cp)
	}
	worker := preflightReport(facts, "worker", true, spec, nil)
	if ports := reportItem(t, &worker, "ports"); ports.Status != "pass" || ports.Expected != "10250" {
		t.Fatalf("worker ports: %+v", ports)
	}
	for _, tc := range []struct {
		err          error
		ssh, collect string
	}{
		{&sshConnectError{errors.New("cannot connect")}, "fail", "skipped"}, {errors.New("no sudo"), "pass", "fail"},
	} {
		rep := preflightReport(hostFacts{}, "worker", true, spec, tc.err)
		if reportItem(t, &rep, "ssh").Status != tc.ssh || reportItem(t, &rep, "collect").Status != tc.collect {
			t.Fatal(rep.Items[:2])
		}
		for _, c := range rep.Items[2:] {
			if c.Status != "skipped" || c.Value != "" || c.Message != "" {
				t.Fatalf("unobserved result: %+v", c)
			}
		}
	}
	if got := (PlanSpec{PackageMirror: "https://test:private@mirror.example:8443/my-repo"}).packageMirrorHost(); got != "mirror.example:8443" {
		t.Fatal("report must use just the repository host and port")
	}
}
