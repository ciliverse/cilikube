package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
)

func TestScheduledBackupResumesWithoutReplacingDeployment(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	s := newTestProvision(t, db, node)
	p := installedPlan(t, s, 0)
	now := time.Date(2026, 12, 20, 17, 55, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	defaults, err := s.Schedules(p.ID)
	if err != nil || len(defaults) != 2 || defaults[0].Enabled || defaults[1].Enabled || defaults[0].NextRun != nil {
		t.Fatalf("default policies: %+v %v", defaults, err)
	}
	enabled := true
	opt := ScheduleInput{Enabled: &enabled, Cron: "0 2 * * *"}
	policy, err := s.SetSchedule(p.ID, runBackup, opt)
	if err != nil || !policy.NextRun.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("UTC+8 schedule: %+v %v", policy, err)
	}
	// Simulate a restart after three missed daily backups.
	s = newTestProvision(t, db, node)
	now = now.Add(72 * time.Hour)
	s.now = func() time.Time { return now }
	_, release, err := s.acquire("other-deployment")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.runDueSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	release()
	if node.count("snapshot save") != 0 {
		t.Fatal("ran during deployment")
	}
	before, _ := s.GetPlan(p.ID)
	for range 2 {
		if err = s.runDueSchedules(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	backups, err := s.ListBackups(p.ID)
	if err != nil || len(backups) != 1 || !backups[0].Scheduled || backups[0].Status != "succeeded" {
		t.Fatalf("catchup backups: %+v %v", backups, err)
	}
	after, _ := s.GetPlan(p.ID)
	if after.Attempt != before.Attempt || after.Log != before.Log || stepKeys(after) != stepKeys(before) {
		t.Fatal("scheduled backup changed deployment history")
	}
	policies, _ := s.Schedules(p.ID)
	if policies[0].LastStatus != "succeeded" || !policies[0].NextRun.After(now) {
		t.Fatal(policies)
	}
	stale := policies[0]
	enabled = false
	if _, err = s.SetSchedule(p.ID, runBackup, opt); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	if err = s.runSchedule(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if node.count("snapshot save") != 1 {
		t.Fatal("stale scan ran disabled backup")
	}
	enabled = true
	if _, err = s.SetSchedule(p.ID, runBackup, opt); err != nil {
		t.Fatal(err)
	}
	if err = s.StartUninstall(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, s, p.ID); done.Status != "uninstalled" {
		t.Fatal(done.Status)
	}
	policies, err = s.Schedules(p.ID)
	if err != nil || policies[0].Enabled || policies[0].NextRun != nil {
		t.Fatalf("policy survived uninstall: %+v %v", policies, err)
	}
}

func expirationReport(expiry, ca time.Time, external bool) string {
	return fmt.Sprintf(`{"certificates":[{"name":"apiserver","expirationDate":%q,"externallyManaged":%t},{"name":"super-admin.conf","missing":true}],"certificateAuthorities":[{"name":"ca","expirationDate":%q}]}`, expiry.Format(time.RFC3339), external, ca.Format(time.RFC3339))
}

func TestCertificateWindowAndValidation(t *testing.T) {
	s := newTestProvision(t, openProvisionDB(t), newFakeCluster())
	plan := installedPlan(t, s, 0)
	now := time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	enabled := true
	for _, in := range []ScheduleInput{{Enabled: &enabled, Cron: "0 2 * * *", RenewBeforeDays: 0}, {Enabled: &enabled, Cron: "0 0 31 2 *", RenewBeforeDays: 30}, {Enabled: &enabled, Cron: "TZ=UTC 0 3 * * *", RenewBeforeDays: 30}} {
		if _, err := s.SetSchedule(plan.ID, certSchedule, in); err == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
	row, err := s.SetSchedule(plan.ID, certSchedule, ScheduleInput{Enabled: &enabled, Cron: "0 3 * * *", RenewBeforeDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	now = row.NextRun.Add(6 * time.Minute)
	if err := s.runDueSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	policies, _ := s.Schedules(plan.ID)
	if policies[1].LastStatus != "skipped" {
		t.Fatalf("late certificate check: %+v", policies[1])
	}
	ca := now.AddDate(5, 0, 0)
	within := now.AddDate(0, 0, 30)
	for _, raw := range []string{expirationReport(within, ca, true), expirationReport(ca, within, false), `{"certificates":[]}`, "not-json"} {
		if _, err := parseCertCheck(raw, now, 30); err == nil {
			t.Fatal("accepted unusable expiration report", raw)
		}
	}
	check, err := parseCertCheck("cilikube-renewal-pending\n[check] config found\n"+expirationReport(within, ca, false), now, 30)
	if err != nil || !check.due || !check.pending {
		t.Fatalf("exact threshold: %+v %v", check, err)
	}
}

type certTestSession func(string) (string, error)

func (f certTestSession) Close() error { return nil }
func (f certTestSession) Run(_ context.Context, _ string, stdin string, w io.Writer) error {
	script, _ := decodeRootScript(stdin)
	out, err := f(script)
	_, _ = io.WriteString(w, out)
	return err
}

func TestRollingCertificateRenewalResumesAfterCredentialSyncFailure(t *testing.T) {
	db := openProvisionDB(t)
	s := newTestProvision(t, db, newFakeCluster())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	expiry := map[string]time.Time{"cp1": now.AddDate(0, 0, 2), "cp2": now.AddDate(0, 0, 5), "cp3": now.AddDate(1, 0, 0)}
	pending := map[string]bool{}
	var calls []string
	s.dial = func(address string, _ int, _, _, _, _ string) (remoteSession, string, error) {
		return certTestSession(func(script string) (string, error) {
			switch {
			case script == certificateCheckScript:
				prefix := ""
				if pending[address] {
					prefix = "cilikube-renewal-pending\n"
				}
				return prefix + expirationReport(expiry[address], now.AddDate(5, 0, 0), false), nil
			case strings.Contains(script, "kubeadm certs renew all"):
				calls = append(calls, address)
				pending[address] = true
				expiry[address] = now.AddDate(1, 0, 0)
			case strings.HasPrefix(script, "cat /etc/kubernetes/admin.conf"):
				return "apiVersion: v1\n", nil
			case strings.Contains(script, "rm -rf -- "+renewalState):
				delete(pending, address)
			}
			return "", nil
		}), "", nil
	}
	cps := []loadedHost{}
	for _, name := range []string{"cp1", "cp2", "cp3"} {
		cps = append(cps, loadedHost{row: store.ProvisionHost{ID: name, Name: name, Address: name, User: "root"}})
	}
	r := provisionRun{s: s, plan: &store.ProvisionPlan{ClusterID: "existing"}, ctx: t.Context(), cps: cps, spec: PlanSpec{APIPort: 6443}}
	s.renewKubeconfig = func(string, []byte) error { return errors.New("credential store offline") }
	if _, err := r.maintainCertificates(30); err == nil || !pending["cp1"] || len(calls) != 1 {
		t.Fatalf("continued after failed sync: %v %v", err, calls)
	}
	s.renewKubeconfig = func(id string, data []byte) error {
		if id != "existing" || !strings.HasPrefix(string(data), "apiVersion:") {
			t.Fatal("wrong cluster credentials")
		}
		return nil
	}
	result, err := r.maintainCertificates(30)
	if err != nil || len(pending) != 0 || strings.Join(calls, ",") != "cp1,cp1,cp2" || !strings.Contains(result, "cp3: checked") {
		t.Fatalf("retry: calls=%v pending=%v result=%s error=%v", calls, pending, result, err)
	}
}

func TestRenewalScriptRetriesWithoutRenewingTwice(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"etc/kubernetes/pki", "etc/kubernetes/manifests", "root/.kube", "run"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"etc/kubernetes/admin.conf", "root/.kube/config"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("old\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.NewReplacer("/etc/kubernetes", dir+"/etc/kubernetes", "/run/cilikube", dir+"/run/cilikube", "/root/.kube", dir+"/root/.kube").Replace(renewCertificatesScript(6443))
	commands := `
sleep() { return 0; }
systemctl() { return 0; }
kubeadm() { echo run >> "$TEST_DIR/renewals"; echo new > "$TEST_DIR/etc/kubernetes/admin.conf"; }
crictl() {
  case "$1" in
    info) return 0;;
    ps) local name=${5#*=}; if [ -f "$TEST_DIR/$name" ]; then echo "$name-new"; else echo "$name-old"; fi;;
    stop) local name=${2%-old}
      if [ "$name" = kube-controller-manager ] && [ ! -f "$TEST_DIR/failure" ]; then touch "$TEST_DIR/failure"; return 1; fi
      touch "$TEST_DIR/$name"
      echo "$name" >> "$TEST_DIR/restarts";;
  esac
}
kubectl() { for c in etcd kube-apiserver kube-controller-manager kube-scheduler; do echo "containerd://$c-new true"; done; }
`
	run := func() error {
		cmd := exec.Command("bash", "-s")
		cmd.Env = append(os.Environ(), "TEST_DIR="+dir)
		cmd.Stdin = strings.NewReader(commands + script)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("script: %s", out)
		}
		return err
	}
	if err := run(); err == nil {
		t.Fatal("expected CRI failure")
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{"renewals": "run\n", "root/.kube/config": "new\n", "restarts": "etcd\nkube-apiserver\nkube-controller-manager\nkube-scheduler\n"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil || string(b) != want {
			t.Fatalf("%s: %s %v", f, b, err)
		}
	}
}
