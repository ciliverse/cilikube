package service

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
)

// Bundles are immutable and content-addressed. The first tar member is always
// the manifest, so listing or opening a bundle does not scan gigabytes of layers.
const MaxBundleBytes int64 = 16 << 30
const maxBundleManifest = 512 << 10

var bundleMemberRE = regexp.MustCompile(`^packages/[a-zA-Z0-9][a-zA-Z0-9.+_:%~=-]{0,230}\.(deb|rpm)$`)
var bundleOSVersionRE = regexp.MustCompile(`^[0-9]+([.][0-9]+)*$`)
var bundleImageRE = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/@:-]{0,510}$`)

type OfflineBundle struct {
	wireReuse       int64             // private build transport metadata; absent from the portable manifest
	ID              string            `json:"id,omitempty"`
	Size            int64             `json:"size,omitempty"`
	PayloadBytes    int64             `json:"payload_bytes,omitempty"`
	Schema          int               `json:"schema"`
	OS              string            `json:"os"`
	OSVersion       string            `json:"os_version"`
	Arch            string            `json:"arch"`
	Version         string            `json:"version"`
	CNI             string            `json:"cni"`
	CNIRepository   string            `json:"cni_repository"`
	ImageRepository string            `json:"image_repository"`
	VIPImage        string            `json:"vip_image,omitempty"`
	Addons          []string          `json:"addons"`
	Images          []string          `json:"images"`
	Files           map[string]string `json:"files,omitempty"`
}

func (b OfflineBundle) matchesHost(f hostFacts) bool {
	return b.OS == f.OS && b.OSVersion == f.OSVersion && b.Arch == f.Arch
}

func canonicalBundleRef(ref string) string {

	if !strings.Contains(ref, "/") {
		ref = "docker.io/library/" + ref
	} else if !strings.HasPrefix(ref, "localhost/") && !strings.ContainsAny(strings.Split(ref, "/")[0], ".:") {
		ref = "docker.io/" + ref
	}
	if !strings.ContainsAny(ref[strings.LastIndex(ref, "/")+1:], ":@") {
		ref += ":latest"
	}
	return ref
}

func bundleExtraImages(spec PlanSpec, addons []string) []string {
	manifest := calicoManifest
	if spec.CNI == "flannel" {
		manifest = flannelManifest
	}
	all := networkManifest(manifest, spec.CNIImageRepository)
	for _, a := range addons {
		all += "\n" + addonManifest(a, spec.ImageRepository)
	}
	var out []string
	for _, m := range imageLineRE.FindAllStringSubmatch(all, -1) {
		ref := canonicalBundleRef(m[2])
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	if spec.EndpointMode == "vip" {
		out = append(out, canonicalBundleRef(spec.kubeVIPImageRef()))
	}
	return out
}

func (b OfflineBundle) validate() error {
	if b.Schema != 1 || !slices.Contains(supportedOS, b.OS) || !bundleOSVersionRE.MatchString(b.OSVersion) || (b.Arch != "x86_64" && b.Arch != "aarch64") || !k8sVersionRE.MatchString(b.Version) {
		return errors.New("invalid bundle format, operating system, architecture or Kubernetes version")
	}
	if (b.CNI != "calico" && b.CNI != "flannel") || b.CNIRepository == "" || validateCNIRepository(b.CNI, b.CNIRepository) != nil || !repoRE.MatchString(b.ImageRepository) {
		return errors.New("invalid bundle image repository or network plugin")
	}
	if _, err := normalizeAddons(b.Addons); err != nil {
		return err
	}
	if len(b.Files) < 2 || len(b.Files) > 4096 || len(b.Images) > 256 {
		return errors.New("invalid bundle inventory")
	}
	ext := ".rpm"
	if b.OS == "ubuntu" || b.OS == "debian" {
		ext = ".deb"
	}
	for name, digest := range b.Files {
		if !sha256RE.MatchString(digest) || (name != "images.tar" && (!bundleMemberRE.MatchString(name) || !strings.HasSuffix(name, ext))) {
			return fmt.Errorf("invalid bundle member %q", name)
		}
	}
	if _, ok := b.Files["images.tar"]; !ok {
		return errors.New("bundle is missing images.tar")
	}
	for _, pkg := range []string{"kubeadm", "kubelet", "kubectl", "cri-tools", "containerd"} {
		found := false
		for name := range b.Files {
			base := strings.TrimPrefix(name, "packages/")
			if strings.HasPrefix(base, pkg+"_") || strings.HasPrefix(base, pkg+"-") || (pkg == "containerd" && (strings.HasPrefix(base, "containerd.io-") || strings.HasPrefix(base, "containerd.io_"))) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("bundle is missing package %s", pkg)
		}
	}
	spec := PlanSpec{CNI: b.CNI, CNIImageRepository: b.CNIRepository, ImageRepository: b.ImageRepository}
	if b.VIPImage != "" {
		spec.EndpointMode = "vip"
		spec.KubeVIPImage = b.VIPImage
	}
	for _, ref := range b.Images {
		if !bundleImageRE.MatchString(ref) {
			return fmt.Errorf("invalid bundle image %q", ref)
		}
	}
	for _, ref := range bundleExtraImages(spec, b.Addons) {
		if !slices.Contains(b.Images, ref) {
			return fmt.Errorf("bundle is missing image %s", ref)
		}
	}
	for _, name := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler", "kube-proxy", "etcd", "pause", "coredns"} {
		found := false
		for _, ref := range b.Images {
			base, tag, _ := strings.Cut(ref[strings.LastIndex(ref, "/")+1:], ":")
			if strings.HasPrefix(ref, b.ImageRepository+"/") && base == name && tag != "" && (!strings.HasPrefix(name, "kube-") || tag == "v"+b.Version) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("bundle is missing the kubeadm image %s for v%s", name, b.Version)
		}
	}
	return nil
}

func (b OfflineBundle) compatible(p *store.ProvisionPlan) error {
	if p.KubernetesVersion != b.Version || p.CNI != b.CNI || p.ImageRepository != b.ImageRepository || (p.CNIImageRepository != "" && p.CNIImageRepository != b.CNIRepository) {
		return errors.New("bundle Kubernetes version, image repository or CNI does not match the plan")
	}
	if p.EndpointMode == "vip" && b.VIPImage != specFromPlan(p).kubeVIPImageRef() {
		return errors.New("bundle does not contain the plan's kube-vip image")
	}
	for _, a := range decodeAddons(p.Addons) {
		if !slices.Contains(b.Addons, a) {
			return fmt.Errorf("bundle is missing add-on %s", a)
		}
	}
	return nil
}

func readBundleManifest(tr *tar.Reader) (OfflineBundle, []byte, error) {
	var b OfflineBundle
	h, err := tr.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Name != "manifest.json" || h.Size <= 0 || h.Size > maxBundleManifest {
		if err != nil && !errors.Is(err, io.EOF) {
			return b, nil, err
		}
		return b, nil, errors.New("expected a CiliKube tar with manifest.json as its first file")
	}
	raw, err := io.ReadAll(tr)
	if err != nil {
		return b, nil, err
	}
	if err = json.Unmarshal(raw, &b); err != nil {
		return b, nil, err
	}
	if rawReuse, ok := h.PAXRecords[bundleReuseKey]; ok {
		b.wireReuse, err = strconv.ParseInt(rawReuse, 10, 64)
		if err != nil || b.wireReuse <= 0 || b.wireReuse > b.PayloadBytes {
			return b, nil, errors.New("invalid bundle reuse size")
		}
	}
	b.ID, b.Size = "", 0
	return b, raw, b.validate()
}

func (s *ProvisionService) OpenBundle(id string) (*os.File, error) {
	if !sha256RE.MatchString(id) {
		return nil, errors.New("invalid offline bundle ID")
	}
	return os.Open(filepath.Join(s.bundleDir, id+".tar"))
}
func (s *ProvisionService) bundleInfo(id string) (OfflineBundle, error) {
	var b OfflineBundle
	f, err := s.OpenBundle(id)
	if err != nil {
		return b, err
	}
	defer f.Close()
	b, _, err = readBundleManifest(tar.NewReader(f))
	if err != nil {
		return b, err
	}
	stat, err := f.Stat()
	if err != nil {
		return b, err
	}
	b.ID, b.Size, b.Files = id, stat.Size(), nil
	return b, nil
}

// containerd exports a named OCI descriptor per selected reference.
func checkBundleImages(input io.Reader, refs []string) error {
	tr := tar.NewReader(input)
	var index struct {
		Manifests []struct {
			Digest      string
			Annotations map[string]string
		}
	}
	blobs := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read OCI image archive: %w", err)
		}
		name := strings.TrimPrefix(h.Name, "./")
		if name == "index.json" {
			if h.Size > 4<<20 || len(index.Manifests) > 0 {
				return errors.New("invalid OCI index")
			}
			if err = json.NewDecoder(tr).Decode(&index); err != nil {
				return err
			}
		} else if digest, ok := strings.CutPrefix(name, "blobs/sha256/"); ok && sha256RE.MatchString(digest) && h.Size > 0 && h.Typeflag == tar.TypeReg {
			if len(blobs) >= 65536 {
				return errors.New("too many OCI blobs")
			}
			blobs["sha256:"+digest] = true
		}
	}
	names := map[string]bool{}
	for _, desc := range index.Manifests {
		if blobs[desc.Digest] {
			names[desc.Annotations["io.containerd.image.name"]] = true
		}
	}
	for _, ref := range refs {
		named := ref
		if tag, digest, ok := strings.Cut(ref, "@"); ok {
			if i := strings.LastIndex(tag, ":"); i > strings.LastIndex(tag, "/") {
				tag = tag[:i]
			}
			named = tag + "@" + digest
		}
		if !names[named] {
			return fmt.Errorf("images.tar does not contain %s", named)
		}
	}
	return nil
}

func (s *ProvisionService) SaveBundle(src io.Reader) (OfflineBundle, error) {
	return s.saveBundle(context.Background(), src, nil)
}

type bundleTransfer struct {
	step          bundleStep
	report        func(bundleStep)
	started, last time.Time
}

func (t *bundleTransfer) Write(p []byte) (int, error) {
	t.step.Done += int64(len(p))
	now := time.Now()
	if now.Sub(t.last) >= time.Second || t.step.Done == t.step.Total {
		elapsed := now.Sub(t.started)
		t.step.Seconds = int64(elapsed.Seconds())
		if t.step.Seconds > 0 {
			t.step.BytesPerSecond = int64(float64(t.step.ReceivedBytes) / elapsed.Seconds())
		}
		t.report(t.step)
		t.last = now
	}
	return len(p), nil
}

type bundleWireReader struct {
	io.Reader
	transfer *bundleTransfer
}

func (r bundleWireReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.transfer.step.ReceivedBytes += int64(n)
	return n, err
}

func (s *ProvisionService) saveBundle(ctx context.Context, src io.Reader, report func(bundleStep)) (OfflineBundle, error) {
	return s.receiveBundle(ctx, src, report, nil)
}

func (s *ProvisionService) receiveBundle(ctx context.Context, src io.Reader, report func(bundleStep), basis *bundleBasis) (OfflineBundle, error) {
	var empty OfflineBundle
	if err := os.MkdirAll(s.bundleDir, 0700); err != nil {
		return empty, err
	}
	f, err := os.CreateTemp(s.bundleDir, ".upload-*")
	if err != nil {
		return empty, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	input := &io.LimitedReader{R: src, N: MaxBundleBytes + 1}
	tr := tar.NewReader(input)
	b, raw, err := readBundleManifest(tr)
	if err != nil {
		if report != nil && input.N < MaxBundleBytes+1 {
			report(bundleStep{Stage: "transfer"})
		}
		return empty, err
	}
	if b.PayloadBytes < 0 || b.PayloadBytes > MaxBundleBytes {
		return empty, errors.New("bundle payload exceeds size limit")
	}
	if b.wireReuse > 0 && basis == nil {
		return empty, errors.New("expected a self-contained installation bundle")
	}
	transfer := bundleTransfer{step: bundleStep{Stage: "transfer", Total: b.PayloadBytes, ReusedBytes: b.wireReuse}, report: report, started: time.Now()}
	var wire io.Reader = tr
	if report != nil {
		wire = bundleWireReader{tr, &transfer}
		report(transfer.step)
	}
	digest := sha256.New()
	buffered := bufio.NewWriterSize(io.MultiWriter(f, digest), 256<<10)
	tw := tar.NewWriter(buffered)
	header := func(name string, size int64) error {
		return tw.WriteHeader(&tar.Header{Name: name, Size: size, Mode: 0600, Typeflag: tar.TypeReg})
	}
	if err = header("manifest.json", int64(len(raw))); err != nil {
		return empty, err
	}
	if _, err = tw.Write(raw); err != nil {
		return empty, err
	}
	// Rewrite as regular files only. The node never extracts uploader-supplied tar headers.
	remaining := b.Files
	var payloadSize, reused int64
	for {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return empty, err
		}
		want, ok := remaining[h.Name]
		if !ok || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > MaxBundleBytes {
			return empty, fmt.Errorf("unexpected or duplicate bundle member %q", h.Name)
		}
		member, size, err := basis.member(h, wire)
		if err != nil {
			return empty, err
		}
		payloadSize += size
		reused += size - h.Size
		if size <= 0 || payloadSize > MaxBundleBytes || reused > b.wireReuse || (b.PayloadBytes > 0 && payloadSize > b.PayloadBytes) {
			return empty, errors.New("invalid bundle payload size")
		}
		if err = header(h.Name, size); err != nil {
			return empty, err
		}
		hash := sha256.New()
		writers := []io.Writer{tw, hash}
		if report != nil {
			transfer.step.Item = h.Name
			writers = append(writers, &transfer)
		}
		src := io.TeeReader(bundleContextReader{ctx, member}, io.MultiWriter(writers...))
		if h.Name == "images.tar" {
			if err = checkBundleImages(src, b.Images); err != nil {
				return empty, err
			}
		}
		if _, err = io.Copy(io.Discard, src); err != nil {
			return empty, err
		}
		if hex.EncodeToString(hash.Sum(nil)) != want {
			return empty, fmt.Errorf("SHA-256 mismatch for %s", h.Name)
		}
		delete(remaining, h.Name)
	}
	if len(remaining) != 0 {
		return empty, errors.New("bundle is truncated or missing inventory files")
	}
	if reused != b.wireReuse || (b.PayloadBytes > 0 && payloadSize != b.PayloadBytes) {
		return empty, errors.New("bundle payload size differs from manifest")
	}
	tail, err := io.ReadAll(io.LimitReader(input, 1<<20))
	if err != nil {
		return empty, err
	}
	if len(tail) == 1<<20 || len(bytes.Trim(tail, "\x00")) != 0 || input.N == 0 {
		return empty, errors.New("invalid tar trailer or bundle exceeds 16 GiB")
	}
	if report != nil {
		transfer.step.Stage, transfer.step.Item, transfer.step.Total = "save", "", payloadSize
		transfer.step.Seconds = int64(time.Since(transfer.started).Seconds())
		report(transfer.step)
	}
	if err = tw.Close(); err != nil {
		return empty, err
	}
	if err = buffered.Flush(); err != nil {
		return empty, err
	}
	if err = f.Sync(); err != nil {
		return empty, err
	}
	stat, err := f.Stat()
	if err != nil {
		return empty, err
	}
	if stat.Size() > MaxBundleBytes {
		return empty, errors.New("installation bundle exceeds 16 GiB")
	}
	if err = f.Close(); err != nil {
		return empty, err
	}
	b.ID, b.Size, b.Files = hex.EncodeToString(digest.Sum(nil)), stat.Size(), nil
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	if err = os.Rename(f.Name(), filepath.Join(s.bundleDir, b.ID+".tar")); err != nil {
		return empty, err
	}
	return b, nil
}

type OfflineState struct {
	BundleID     string               `json:"bundle_id"`
	BuildStatus  string               `json:"build_status"`
	Progress     *BundleBuildProgress `json:"build_progress,omitempty"`
	BuildMessage string               `json:"build_message"`
	BuiltID      string               `json:"built_id"`
	Bundles      []OfflineBundle      `json:"bundles"`
}

func (s *ProvisionService) OfflineState(id string) (OfflineState, error) {
	state := OfflineState{Bundles: []OfflineBundle{}}
	if err := s.ready(); err != nil {
		return state, err
	}
	var p store.ProvisionPlan
	if err := s.db.First(&p, "id = ?", id).Error; err != nil {
		return state, err
	}
	state.BundleID, state.BuildStatus, state.BuildMessage, state.BuiltID = p.OfflineBundleID, p.BundleBuildStatus, p.BundleBuildMessage, p.BuiltBundleID
	if p.BundleBuildProgress != "" {
		var progress BundleBuildProgress
		if json.Unmarshal([]byte(p.BundleBuildProgress), &progress) == nil && slices.Contains(bundleStages, progress.Stage) {
			state.Progress = &progress
		}
	}
	items, err := s.ListBundles()
	state.Bundles = items
	return state, err
}

func (s *ProvisionService) ListBundles() ([]OfflineBundle, error) {
	items := []OfflineBundle{}
	entries, err := os.ReadDir(s.bundleDir)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		key, ok := strings.CutSuffix(e.Name(), ".tar")
		if !ok || !sha256RE.MatchString(key) {
			continue
		}
		b, err := s.bundleInfo(key)
		if err != nil {
			return nil, err
		}
		items = append(items, b)
	}
	return items, nil
}
