package service

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
)

func bundleTestTar(t *testing.T, entries []string, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range entries {
		data := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Typeflag: tar.TypeReg, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func sampleBundle(t *testing.T, damage string) []byte {
	t.Helper()
	b := OfflineBundle{Schema: 1, OS: "ubuntu", OSVersion: "24.04", Arch: "x86_64", Version: "1.32.2", CNI: "calico", CNIRepository: "quay.io/calico", ImageRepository: defaultImageRepository}
	b.Images = bundleExtraImages(PlanSpec{CNI: b.CNI, CNIImageRepository: b.CNIRepository}, nil)
	for _, name := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler", "kube-proxy", "etcd", "pause", "coredns"} {
		b.Images = append(b.Images, b.ImageRepository+"/"+name+":v"+b.Version)
	}
	blob := []byte("sample")
	if damage == "large layer" {
		blob = bytes.Repeat(blob, 32768)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(blob))
	descriptors := []map[string]any{}
	for _, name := range b.Images {
		if strings.Contains(name, "@") {
			tag, d, _ := strings.Cut(name, "@")
			name = tag[:strings.LastIndex(tag, ":")] + "@" + d
		}
		descriptors = append(descriptors, map[string]any{"digest": "sha256:" + digest, "annotations": map[string]string{"io.containerd.image.name": name}})
	}
	if damage == "missing image" {
		descriptors = descriptors[1:]
	}
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": descriptors})
	image := bundleTestTar(t, []string{"index.json", "blobs/sha256/" + digest}, map[string][]byte{"index.json": index, "blobs/sha256/" + digest: blob})
	names := []string{"manifest.json", "images.tar"}
	files := map[string][]byte{"images.tar": image}
	for _, pkg := range []string{"kubeadm", "kubelet", "kubectl", "containerd", "cri-tools"} {
		name := "packages/" + pkg + "_fixture_amd64.deb"
		names = append(names, name)
		files[name] = []byte("fixture")
	}
	b.Files = map[string]string{}
	for path, data := range files {
		b.Files[path] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if damage == "checksum" {
		files[names[2]] = []byte("broken")
	}
	if damage == "duplicate" {
		names = append(names, names[2])
	}
	if damage == "unexpected" {
		names = append(names, "unlisted")
		files["unlisted"] = blob
	}
	files["manifest.json"], _ = json.Marshal(b)
	return bundleTestTar(t, names, files)
}

func TestOfflineBundleInventoryAndReuse(t *testing.T) {
	s := newTestProvision(t, openProvisionDB(t), newFakeCluster())
	s.bundleDir = t.TempDir()
	for _, why := range []string{"checksum", "missing image", "duplicate", "unexpected"} {
		if _, err := s.SaveBundle(bytes.NewReader(sampleBundle(t, why))); err == nil {
			t.Fatalf("accepted %s", why)
		}
	}
	files, err := os.ReadDir(s.bundleDir)
	if err != nil || len(files) != 0 {
		t.Fatalf("retained incomplete upload: %v %v", files, err)
	}
	b, err := s.SaveBundle(bytes.NewReader(sampleBundle(t, "")))
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenBundle(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.SaveBundle(f)
	f.Close()
	if err != nil || again.ID != b.ID {
		t.Fatalf("download / reupload: %v %v", again, err)
	}
	plan := createTestPlan(t, s, 0)
	if err := s.BindBundle(plan.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	state, err := s.OfflineState(plan.ID)
	if err != nil || len(state.Bundles) != 1 || state.BundleID != b.ID {
		t.Fatal(state, err)
	}
	if err = s.StartUpgrade(plan.ID, "1.33.0"); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatal(err)
	}
	input := PlanInput{Name: "another", OfflineBundleID: &b.ID, KubernetesVersion: "1.33.0", ControlPlaneHostIDs: plan.ControlPlaneIDs}
	if _, err = s.CreatePlan(input); err == nil {
		t.Fatal("accepted mismatched version")
	}
	if err = s.BindBundle(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
}

type bundleTestSSH struct {
	scriptedSession
	data   []byte
	onSend func(string)
}

func (s bundleTestSSH) RunReader(_ context.Context, cmd string, src io.Reader, _, _ io.Writer) error {
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, append([]byte("CILIKUBE_BUNDLE_DATA\n"), s.data...)) || !strings.Contains(cmd, "sha256sum -c") {
		return fmt.Errorf("unexpected staging stream")
	}
	s.onSend(s.address)
	return nil
}
func TestOfflineInstallAndScaleShareBoundBundle(t *testing.T) {
	node := newFakeCluster()
	s := newTestProvision(t, openProvisionDB(t), node)
	s.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	s.bundleDir = t.TempDir()
	b, err := s.SaveBundle(bytes.NewReader(sampleBundle(t, "")))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.bundleDir, b.ID+".tar"))
	if err != nil {
		t.Fatal(err)
	}
	plan := createTestPlan(t, s, 0)
	addresses := make(chan string, 10)
	s.dial = func(addr string, _ int, _, _, _, _ string) (remoteSession, string, error) {
		return bundleTestSSH{scriptedSession{addr, node}, data, func(a string) { addresses <- a }}, "SHA256:test", nil
	}
	if err = s.BindBundle(plan.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, s, plan.ID); done.Status != "succeeded" {
		t.Fatal(done.Status, done.Log)
	}
	if len(addresses) != 1 || <-addresses != "192.0.2.10" {
		t.Fatal("unexpected initial staging")
	}
	h, err := s.CreateHost(HostInput{Name: "wk", Address: "192.0.2.21", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	node.replies["ds/calico-node"] = b.Images[0] + "\n"
	if err = s.StartScale(plan.ID, []string{h.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, s, plan.ID); done.Status != "succeeded" || !slices.Contains(done.WorkerIDs, h.ID) {
		t.Fatal(done.Status, done.Log)
	}
	if len(addresses) != 1 || <-addresses != h.Address {
		t.Fatal("existing nodes should not receive another bundle")
	}
	for _, bad := range []string{"kubeadm config images pull", "crictl pull", "apt-get update", "Release.key"} {
		if node.count(bad) > 0 {
			t.Errorf("offline run attempted %s", bad)
		}
	}
	if node.count("images import") != 2 {
		t.Fatalf("expected imports on both machines")
	}
	if !strings.Contains(InitScript(PlanSpec{Offline: &b}, "192.0.2.10"), "imagePullPolicy: Never") {
		t.Fatal("missing offline init policy")
	}
	node.replies["ds/calico-node"] = "quay.io/calico/node:changed"
	if err = s.checkLiveBundle(t.Context(), store.ProvisionPlan{ControlPlaneIDs: `["` + plan.ControlPlaneIDs[0] + `"]`, CNI: "calico"}, b); err == nil {
		t.Fatal("accepted uncached live image")
	}
	f := hostFacts{OS: "ubuntu", OSVersion: "24.04", Arch: "aarch64", DiskVarMB: 100000}
	report := preflightReport(f, "worker", true, PlanSpec{Offline: &b}, nil)
	found := false
	for _, item := range report.Items {
		if item.Key == "offline_bundle" && item.Status == "fail" {
			found = true
		}
	}
	if !found {
		t.Fatal("platform mismatch not rejected")
	}
}

func TestOfflineBuildScriptOnReferenceHost(t *testing.T) {
	// Run the actual builder through the sudo/SSH script bootstrap. Stand-ins for
	// the package manager and CRI keep this test independent of registries.
	raw := sampleBundle(t, "large layer")
	tr := tar.NewReader(bytes.NewReader(raw))
	b, _, err := readBundleManifest(tr)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		path := filepath.Join(dir, filepath.Base(h.Name))
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	controls := []string{}
	for _, ref := range b.Images {
		if strings.HasPrefix(ref, defaultImageRepository+"/") {
			controls = append(controls, ref)
		}
	}
	p := store.ProvisionPlan{KubernetesVersion: b.Version, CNI: b.CNI, CNIImageRepository: b.CNIRepository, ImageRepository: b.ImageRepository}
	scriptFor := func(cached []string) string {
		return strings.Replace(bundleBuildScript(p, specFromPlan(&p), nil, cached), ". /etc/os-release", `ID=ubuntu
VERSION="24.04.3 LTS (Noble Numbat)"
VERSION_ID=24.04`, 1)
	}
	pre := `kubeadm(){
  if [ "$1" = version ]; then echo "$FIXTURE_KUBEADM"; return; fi
  [[ "$*" = *"--kubernetes-version v1.32.2 "* ]] || return 42
  echo "$CORE"
}
dpkg-query(){ case "$*" in *containerd.io*) return 1;; *) echo '1.32.2-1';; esac; }
apt-get(){ echo 'apt: download complete'; cp "$FIXTURE"/*.deb packages/; }
timeout(){ shift; "$@"; }
crictl(){
  if [ "$1" = inspecti ]; then echo '{"status":{"size":"100"}}'; return; fi
  [[ "$1" = pull && "$2" = "$PINNED" && "$MODE" = cri ]] || return 1
  touch repaired
}
ctr(){
  case "$*" in
    *--help*) echo '--local --skip-metadata';;
    *'images check '*)
        local name=${5#name==} digest=$DIGEST status=complete
        name=${name//\"/}
        if [[ "$name" == *@* ]]; then digest=${name##*@}; fi
        if [[ "$name" == "$NEEDS_REPAIR" && "$MODE" != cached && ! -f repaired ]]; then status=incomplete; fi
        echo "$name manifest $digest $status (14/18) 1MiB/2MiB false";;
    *'content fetch '*)
        [[ "${!#}" = "$PINNED" && "$*" = *"--platform linux/amd64"* && "$*" = *"--skip-metadata"* ]] || return 42
        case "$MODE" in repaired) touch repaired;; noop) return 0;; *) return 1;; esac;;
    *'images export '*)
        [[ "$MODE" = cached || -f repaired ]] || return 1
        cp "$FIXTURE/images.tar" images.tar;;
    *) return 42;;
  esac
}
uname(){ echo x86_64; }
`
	needsRepair := b.ImageRepository + "/etcd:v" + b.Version
	digest := "sha256:" + strings.Repeat("a", 64)
	run := func(installed, mode string, cached ...string) ([]byte, string, error) {
		cmdText, stdin := rootCommand("root", "", "", pre+scriptFor(cached))
		cmd := exec.Command("bash", "-c", cmdText)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "FIXTURE="+dir, "CORE="+strings.Join(controls, "\n"), "FIXTURE_KUBEADM="+installed, "MODE="+mode,
			"DIGEST="+digest, "NEEDS_REPAIR="+needsRepair, "PINNED="+b.ImageRepository+"/etcd@"+digest)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return out, stderr.String(), err
	}
	out, stderr, err := run("v1.31.1", "cached")
	if err == nil || len(out) != 0 || !strings.Contains(stderr, "on ubuntu 24.04: plan requires v1.32.2, reference node has v1.31.1") {
		t.Fatalf("version mismatch: %v %s", err, stderr)
	}
	for _, mode := range []string{"cached", "cri", "noop", "unreachable"} {
		data, diagnostics, err := run("v"+b.Version, mode)
		var repairing []string
		tail := readBundleStderr(strings.NewReader(diagnostics), func(p bundleStep) {
			if p.Repairing {
				repairing = append(repairing, p.Item)
			}
		})
		if mode == "cached" {
			if err != nil || len(data) == 0 || len(repairing) != 0 {
				t.Fatalf("complete cache: %v %s", err, diagnostics)
			}
			continue
		}
		if !slices.Equal(repairing, []string{needsRepair}) {
			t.Fatal(mode, repairing, diagnostics)
		}
		if mode == "cri" {
			if err != nil || len(data) == 0 {
				t.Fatalf("CRI fallback: %v %s", err, diagnostics)
			}
			continue
		}
		if err == nil || len(data) != 0 || !strings.Contains(tail, needsRepair) || !strings.Contains(tail, digest) || strings.Contains(tail, "apt:") {
			t.Fatal(mode, err, len(data), tail)
		}
	}
	out, stderr, err = run("v"+b.Version, "repaired")
	if err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	// The binary archive and progress events travel down separate SSH streams.
	var stages []string
	last := map[string]bundleStep{}
	record := func(p bundleStep) {
		if len(stages) == 0 || stages[len(stages)-1] != p.Stage {
			stages = append(stages, p.Stage)
		}
		last[p.Stage] = p
	}
	readBundleStderr(strings.NewReader(stderr), record)
	svc := ProvisionService{bundleDir: t.TempDir()}
	got, err := svc.saveBundle(t.Context(), bytes.NewReader(out), record)
	if err != nil || got.Version != b.Version || got.OSVersion != "24.04" {
		t.Fatalf("generated bundle rejected: %v %s", err, stderr)
	}
	if !slices.Equal(stages, bundleStages[1:]) {
		t.Fatal(stages)
	}
	if p := last["images"]; p.Done != int64(len(got.Images)) || p.Total != p.Done || p.Item == "" {
		t.Fatal(p)
	}
	for _, stage := range []string{"checksum", "transfer"} {
		p := last[stage]
		if p.Done <= 0 || p.Done != p.Total || p.Done != got.PayloadBytes || p.Item == "" {
			t.Fatal(p)
		}
	}
	basis := svc.openBundleBasis(t.Context(), got.ID)
	if basis == nil {
		t.Fatal("missing basis")
	}
	defer basis.file.Close()
	var cached []string
	for digest := range basis.blocks {
		cached = append(cached, digest)
	}
	build := func(cached ...string) []byte {
		t.Helper()
		data, stderr, err := run("v"+b.Version, "cached", cached...)
		if err != nil {
			t.Fatal(err, stderr)
		}
		return data
	}
	delta := build(cached...)
	repeated, err := svc.receiveBundle(t.Context(), bytes.NewReader(delta), record, basis)
	step := last["save"]
	if err != nil || repeated.ID != got.ID || step.ReceivedBytes != 0 || step.ReusedBytes != got.PayloadBytes || len(delta) >= len(out)/2 {
		t.Fatal("full reuse", err, step)
	}
	if _, err = svc.SaveBundle(bytes.NewReader(delta)); err == nil {
		t.Fatal("upload accepted an incomplete transport archive")
	}

	// A repacked OCI archive and one changed package should reuse the byte range
	// of the layer, even though the hash of the whole images.tar has changed.
	f, err := os.OpenFile(filepath.Join(dir, "images.tar"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(make([]byte, 512))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "kubeadm_fixture_amd64.deb"), []byte("new package bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	full, err := svc.SaveBundle(bytes.NewReader(build()))
	if err != nil {
		t.Fatal(err)
	}
	delta = build(cached...)
	changed, err := svc.receiveBundle(t.Context(), bytes.NewReader(delta), record, basis)
	step = last["save"]
	if err != nil || changed.ID != full.ID || changed.ID == got.ID || step.ReusedBytes < 192<<10 || step.ReceivedBytes <= 0 || step.ReceivedBytes+step.ReusedBytes != changed.PayloadBytes {
		t.Fatal("partial reuse", err, step)
	}
	// Reject a bad cache range even when a valid package was already published.
	for hash, extent := range basis.blocks {
		basis.blocks[hash] = bundleExtent{0, extent.size}
	}
	if _, err = svc.receiveBundle(t.Context(), bytes.NewReader(delta), record, basis); err == nil {
		t.Fatal("accepted incorrect cached contents")
	}

}

func TestCanceledBuildReleasesSlot(t *testing.T) {
	node := newFakeCluster()
	s := newTestProvision(t, openProvisionDB(t), node)
	s.bundleDir = t.TempDir()
	p := createTestPlan(t, s, 0)
	node.block = "BUNDLE_SPEC="
	if err := s.StartBundleBuild(p.ID, p.ControlPlaneIDs[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(p.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state, err := s.OfflineState(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if state.BuildStatus == "canceled" && len(state.Bundles) == 0 && state.Progress != nil && state.Progress.Stage == "reference" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("build did not stop")
}

type bundleProgressSSH struct {
	scriptedSession
	run func(context.Context, io.Writer, io.Writer) error
}

func (s bundleProgressSSH) RunSplit(ctx context.Context, _, _ string, stdout, stderr io.Writer) error {
	return s.run(ctx, stdout, stderr)
}

func TestBundleBuildProgressSurvivesRefreshAndRetry(t *testing.T) {
	node := newFakeCluster()
	s := newTestProvision(t, openProvisionDB(t), node)
	s.bundleDir = t.TempDir()
	p := createTestPlan(t, s, 0)
	host := p.ControlPlaneIDs[0]
	t.Cleanup(func() { _ = s.Cancel(p.ID) })
	next := make(chan func(context.Context, io.Writer, io.Writer) error, 2)
	s.dial = func(addr string, _ int, _, _, _, _ string) (remoteSession, string, error) {
		return bundleProgressSSH{scriptedSession{addr, node}, func(ctx context.Context, out, diagnostics io.Writer) error {
			select {
			case run := <-next:
				return run(ctx, out, diagnostics)
			case <-ctx.Done():
				return ctx.Err()
			}
		}}, "SHA256:test", nil
	}
	wait := func(status, stage string) OfflineState {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			state, err := s.OfflineState(p.ID)
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			idle := s.runningID == ""
			s.mu.Unlock()
			if state.BuildStatus == status && state.Progress != nil && state.Progress.Stage == stage && (status == "building" || idle) {
				if state.Progress.Host != "cp" {
					t.Fatal(state.Progress)
				}
				return state
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("did not reach %s / %s", status, stage)
		return OfflineState{}
	}

	fail := make(chan struct{})
	next <- func(ctx context.Context, _ io.Writer, diagnostics io.Writer) error {
		fmt.Fprint(diagnostics, strings.Repeat("x", 10000)+"\n"+progressPrefix+"images\t2")
		fmt.Fprint(diagnostics, "\t5\tquay.io/calico/node:v1\n")
		select {
		case <-fail:
			fmt.Fprint(diagnostics, "cannot reach https://user:private@registry.example/foo")
			return errors.New("pull failed")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := s.StartBundleBuild(p.ID, host); err != nil {
		t.Fatal(err)
	}
	state := wait("building", "images")
	if p := state.Progress; p.Done != 2 || p.Total != 5 || p.Item != "quay.io/calico/node:v1" {
		t.Fatal(p)
	}
	close(fail)
	state = wait("failed", "images")
	if state.BuiltID != "" || !strings.Contains(state.BuildMessage, "cannot reach") || strings.Contains(state.BuildMessage, "private") {
		t.Fatal(state)
	}

	if err := s.StartBundleBuild(p.ID, host); err != nil {
		t.Fatal(err)
	}
	state = wait("building", "reference")
	if state.Progress.Done != 0 || state.Progress.Item != "" || state.BuildMessage != "" {
		t.Fatal(state)
	}
	archive := sampleBundle(t, "")
	next <- func(_ context.Context, out, _ io.Writer) error { _, err := out.Write(archive); return err }
	state = wait("ready", "save")
	if state.BuiltID == "" || len(state.Bundles) != 1 || state.BundleID != "" {
		t.Fatal(state)
	}
}

func TestBundleCancelBeforePublish(t *testing.T) {
	s := ProvisionService{bundleDir: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := s.saveBundle(ctx, bytes.NewReader(sampleBundle(t, "")), func(p bundleStep) {
		if p.Stage == "save" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(s.bundleDir); err != nil || len(files) != 0 {
		t.Fatalf("incomplete build remains: %v %v", files, err)
	}
}

func TestBundleLibraryReuseAndInvalidRanges(t *testing.T) {
	s := ProvisionService{bundleDir: t.TempDir()}
	b, err := s.SaveBundle(bytes.NewReader(sampleBundle(t, "")))
	if err != nil {
		t.Fatal(err)
	}
	p := store.ProvisionPlan{KubernetesVersion: b.Version, CNI: b.CNI, ImageRepository: b.ImageRepository}
	host := store.ProvisionHost{OS: b.OS, OSVersion: b.OSVersion, Arch: b.Arch}
	basis := s.priorBundle(t.Context(), &p, host)
	if basis == nil {
		t.Fatal("new plan did not reuse its matching library bundle")
	}
	defer basis.file.Close()
	host.Arch = "aarch64"
	if other := s.priorBundle(t.Context(), &p, host); other != nil {
		other.file.Close()
		t.Fatal("used an incompatible library bundle")
	}
	var hash string
	for key := range basis.blocks {
		hash = key
		break
	}
	for _, plan := range []string{"[]", "[{}", `[{"at":0,"hash":"unknown"}]`, fmt.Sprintf(`[{"at":-1,"hash":%q}]`, hash),
		fmt.Sprintf(`[{"at":2,"hash":%q}]`, hash), fmt.Sprintf(`[{"at":0,"hash":%q},{"at":0,"hash":%q}]`, hash, hash)} {
		if _, _, err := basis.member(&tar.Header{Size: 1, PAXRecords: map[string]string{bundleCopyKey: plan}}, strings.NewReader("a")); err == nil {
			t.Fatalf("accepted invalid reuse ranges: %s", plan)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if basis := s.openBundleBasis(ctx, b.ID); basis != nil {
		basis.file.Close()
		t.Fatal("indexed a canceled build")
	}
}
