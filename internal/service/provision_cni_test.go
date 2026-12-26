package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCNIManifestAndPullCoverTheSameImages(t *testing.T) {
	for _, tc := range []struct {
		cni      string
		upstream string
		count    int
	}{
		{"calico", "docker.io/calico", 3},
		{"flannel", "ghcr.io/flannel-io", 2},
	} {
		for _, repo := range []string{daoCloudMirror + tc.upstream, "registry.example.test:5000/network"} {
			spec := singleSpec()
			spec.CNI, spec.CNIImageRepository = tc.cni, repo
			manifest := decodeEmbeddedManifest(t, CNIScript(spec))
			dir := t.TempDir()
			mock := filepath.Join(dir, "crictl")
			if err := os.WriteFile(mock, []byte("#!/bin/sh\ncase \"$1\" in inspecti) exit 1;; pull) echo \"$2\" >> \"$PULLS\";; esac\n"), 0755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-s")
			cmd.Stdin = strings.NewReader(cniPullScript(manifest))
			pulls := filepath.Join(dir, "pulls")
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "PULLS="+pulls)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v: %s", repo, err, out)
			}
			raw, err := os.ReadFile(pulls)
			if err != nil || len(strings.Fields(string(raw))) != tc.count {
				t.Fatalf("pulls for %s: %s, %v", repo, raw, err)
			}
			for _, line := range imageLineRE.FindAllStringSubmatch(manifest, -1) {
				ref := line[2]
				if !strings.HasPrefix(ref, repo+"/") || !strings.Contains(string(raw), ref+"\n") {
					t.Fatalf("workload image %s missing from pulls", ref)
				}
				if strings.HasPrefix(repo, daoCloudMirror) != strings.Contains(ref, "@sha256:") {
					t.Fatalf("unexpected digest in %s", ref)
				}
			}
		}
	}
}

func TestVerifyFailureCanResumeWithAnotherCNIRepository(t *testing.T) {
	node := newFakeCluster()
	svc := newTestProvision(t, openProvisionDB(t), node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 1)
	node.failOnce("for image in " + daoCloudMirror)
	node.failOnce("WANT=2")
	if err := svc.Start(plan.ID, "fresh"); err != nil {
		t.Fatal(err)
	}
	first := waitPlan(t, svc, plan.ID)
	if first.Status != "failed" || first.Progress.StepKey != "verify" || node.count("for image in quay.io/calico/") != 2 {
		t.Fatalf("expected fallback pulls on both nodes before verify: %+v", first.Progress)
	}
	if err := svc.ResumeWithCNIRepository(plan.ID, "https://registry.example.test/bad"); err == nil {
		t.Fatal("invalid source accepted at resume")
	}
	if err := svc.ResumeWithCNIRepository(plan.ID, "registry.example.test/team/"); err != nil {
		t.Fatal(err)
	}
	second := waitPlan(t, svc, plan.ID)
	if second.Status != "succeeded" || second.CNIImageRepository != "registry.example.test/team" ||
		node.count("==> apply calico") != 2 || node.count("kubeadm init --config") != 1 || node.count("for image in registry.example.test/team/") != 2 {
		t.Fatalf("resume did not replace the network images and preserve init: %+v, %s", second.Progress, second.Log)
	}
}

func TestUnavailableExplicitCNIRepositoryStopsBeforeApply(t *testing.T) {
	node := newFakeCluster()
	svc := newTestProvision(t, openProvisionDB(t), node)
	plan := createTestPlan(t, svc, 0)
	in := PlanInput{Name: plan.Name, ControlPlaneHostIDs: plan.ControlPlaneIDs, CNIImageRepository: "registry.example.test/team"}
	updated, err := svc.UpdatePlan(plan.ID, in)
	if err != nil || updated.CNIImageRepository != in.CNIImageRepository {
		t.Fatalf("update repo: %v", err)
	}
	node.failOnce("for image in " + in.CNIImageRepository)
	if err := svc.Start(plan.ID, "fresh"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "failed" || done.Progress.StepKey != "network" || node.count("==> apply calico") != 0 || node.count("for image in ") != 1 {
		t.Fatalf("unexpected apply or fallback: %+v", done.Progress)
	}
}

func TestMissingCRIToolsOnPreparedNode(t *testing.T) {
	for _, tc := range []struct {
		manager string
		args    string
	}{
		{"apt-get", "install -y -q --no-install-recommends cri-tools"},
		{"dnf", "-y -q --disableexcludes=kubernetes install cri-tools"},
		{"yum", "-y -q --disableexcludes=kubernetes install cri-tools"},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			dir := t.TempDir()
			writeTool := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			writeTool(tc.manager, `echo "$*" >> "$PATH/packages"
exec /bin/ln -s "$PATH/crictl-installed" "$PATH/crictl"`)
			writeTool("crictl-installed", `[ "$*" = "images -q" ]`)
			writeTool("timeout", `shift; exec "$@"`)
			// Only the temporary programs are visible. Running twice must install just once.
			out, err := runCNIProbe(t, dir, ensureCRITools+checkCRIImageService+ensureCRITools+checkCRIImageService)
			if err != nil || strings.Count(out, "can reach the containerd image service") != 2 {
				t.Fatalf("repair failed: %v %s", err, out)
			}
			packages, err := os.ReadFile(filepath.Join(dir, "packages"))
			if err != nil || string(packages) != tc.args+"\n" {
				t.Fatalf("unexpected package installation: %q %v", packages, err)
			}
		})
	}
}

func runCNIProbe(t *testing.T, path, script string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", "-s")
	cmd.Env = []string{"PATH=" + path}
	cmd.Stdin = strings.NewReader(scriptHeader + script)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func TestCNIReportsLocalAndPullFailures(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "apt-get"), []byte("#!/bin/sh\nexit 100\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if out, err := runCNIProbe(t, dir, ensureCRITools); err == nil || !strings.Contains(out, "installation of cri-tools failed") {
		t.Fatalf("package failure: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "timeout"), []byte("#!/bin/sh\nshift; exec \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "crictl"), []byte(`#!/bin/sh
case "$1" in
  images) echo "connection refused" >&2 ;;
  pull) echo "unauthorized: authentication required" >&2 ;;
esac
exit 1
`), 0755); err != nil {
		t.Fatal(err)
	}
	if out, err := runCNIProbe(t, dir, checkCRIImageService); err == nil || !strings.Contains(out, "connection refused") {
		t.Fatalf("CRI failure: %v %s", err, out)
	}
	if out, err := runCNIProbe(t, dir, cniPullScript(calicoManifest)); err == nil || !strings.Contains(out, "exit 1): unauthorized: authentication required") || strings.Contains(out, "timed out") {
		t.Fatalf("pull failure: %v %s", err, out)
	}
}

func TestCNIClientFailureStopsBeforeTryingRegistries(t *testing.T) {
	node := newFakeCluster()
	svc := newTestProvision(t, openProvisionDB(t), node)
	plan := createTestPlan(t, svc, 0)
	node.failOnce("cannot list images through the containerd image service")
	if err := svc.Start(plan.ID, "fresh"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "failed" || done.Progress.StepKey != "network" || node.count("for image in ") != 0 ||
		node.count("==> apply calico") != 0 || strings.Contains(done.Progress.StepError, "could not pull") {
		t.Fatalf("client failure misreported as a registry failure: %+v", done.Progress)
	}
}
