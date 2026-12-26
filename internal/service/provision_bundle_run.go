package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
)

//go:embed provisionassets/build-bundle.sh
var buildBundleBody string

//go:embed provisionassets/encode-bundle.py
var encodeBundleBody string

func bundleBuildScript(p store.ProvisionPlan, spec PlanSpec, live, cached []string) string {
	b := OfflineBundle{Schema: 1, Version: spec.bareVersion(), CNI: spec.CNI, CNIRepository: spec.CNIImageRepository, ImageRepository: spec.ImageRepository, Addons: decodeAddons(p.Addons)}
	if spec.EndpointMode == "vip" {
		b.VIPImage = spec.kubeVIPImageRef()
	}
	raw, _ := json.Marshal(b)
	var args []string
	for _, ref := range append(bundleExtraImages(spec, b.Addons), live...) {
		args = append(args, shellQuote(ref))
	}
	return scriptHeader + spec.proxyExports() + "BUNDLE_CACHE=" + shellQuote(strings.Join(cached, "\n")) + "\nBUNDLE_SPEC=" + shellQuote(base64.StdEncoding.EncodeToString(raw)) + "\nreadonly CILIKUBE_K8S_VERSION=" + shellQuote(b.Version) + "\nREPO=" + shellQuote(b.ImageRepository) + "\nEXTRA_IMAGES=(" + strings.Join(args, " ") + ")\n" + buildBundleBody +
		"\npython3 - <<'CILIKUBE_BUNDLE_PY'\n" + encodeBundleBody + "\nCILIKUBE_BUNDLE_PY\n"
}

// Read workload templates rather than guessing which mirror the original online
// install selected. A later scale also checks for image changes since packaging.
func (s *ProvisionService) liveSystemImages(ctx context.Context, p store.ProvisionPlan) ([]string, error) {
	cps := decodeIDs(p.ControlPlaneIDs)
	if len(cps) == 0 {
		return nil, errors.New("plan has no control plane")
	}
	h, err := s.loadHost(cps[0])
	if err != nil {
		return nil, err
	}
	resources := []string{"kube-system ds/calico-node", "kube-system deploy/calico-kube-controllers"}
	if p.CNI == "flannel" {
		resources = []string{"kube-flannel ds/kube-flannel-ds"}
	}
	resources = append(resources, "kube-system ds/kube-proxy", "kube-system deploy/coredns")
	for _, name := range decodeAddons(p.Addons) {
		if target, ok := addonRollouts[name]; ok {
			resources = append(resources, target.namespace+" deploy/"+target.deployment)
		}
	}
	var script strings.Builder
	script.WriteString(scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n")
	for _, resource := range resources {
		fmt.Fprintf(&script, "kubectl -n %s get %s -o jsonpath='{.spec.template.spec.containers[*].image}{\" \"}{.spec.template.spec.initContainers[*].image}{\"\\n\"}'\n", strings.Fields(resource)[0], strings.Fields(resource)[1])
	}
	var out bytes.Buffer
	err = s.streamRoot(ctx, h, script.String(), &out)
	if err != nil {
		return nil, err
	}
	refs := strings.Fields(out.String())
	if len(refs) == 0 {
		return nil, errors.New("installed CNI returned no images")
	}
	for i, ref := range refs {
		if !bundleImageRE.MatchString(ref) {
			return nil, errors.New("invalid installed workload image reference")
		}
		refs[i] = canonicalBundleRef(ref)
	}
	return refs, nil
}
func (s *ProvisionService) checkLiveBundle(ctx context.Context, p store.ProvisionPlan, b OfflineBundle) error {
	refs, err := s.liveSystemImages(ctx, p)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if !slices.Contains(b.Images, ref) {
			return fmt.Errorf("offline bundle does not contain installed workload image %s", ref)
		}
	}
	return nil
}
func (s *ProvisionService) StartBundleBuild(id, hostID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx, release, err := s.acquire(id)
	if err != nil {
		return err
	}
	started := false
	defer func() {
		if !started {
			release()
		}
	}()
	var plan store.ProvisionPlan
	if err = s.db.First(&plan, "id = ?", id).Error; err != nil {
		return err
	}
	if plan.CNI == "cilium" {
		return errors.New("offline bundles currently support Calico and Flannel")
	}
	host, err := s.loadHost(hostID)
	if err != nil {
		return err
	}
	reporter := bundleReporter{
		current: BundleBuildProgress{Host: host.row.Name, bundleStep: bundleStep{Stage: "reference"}},
		persist: func(progress string) error {
			return s.write(func(db *gorm.DB) error {
				return db.Model(&store.ProvisionPlan{}).Where("id = ? AND bundle_build_status = ?", id, "building").
					UpdateColumn("bundle_build_progress", progress).Error
			})
		},
	}
	if err = s.write(func(db *gorm.DB) error {
		return db.Model(&plan).Updates(map[string]any{"bundle_build_status": "building", "bundle_build_progress": reporter.current.encode(), "bundle_build_message": ""}).Error
	}); err != nil {
		return err
	}
	started = true
	go func() {
		defer release()
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		idle := errors.New("bundle build made no progress for two hours")
		timer := time.AfterFunc(2*time.Hour, func() { cancel(idle) })
		defer timer.Stop()
		bundle, err := s.buildBundle(ctx, plan, host, func(step bundleStep) {
			timer.Reset(2 * time.Hour)
			reporter.report(step)
		})
		state, msg := "ready", ""
		if err != nil {
			state, msg = "failed", trimText(redactSecrets(err.Error()), 1800)
			if errors.Is(context.Cause(ctx), idle) {
				msg = idle.Error()
			} else if errors.Is(ctx.Err(), context.Canceled) {
				state, msg = "canceled", ""
			}
		}
		_ = s.write(func(db *gorm.DB) error {
			updates := map[string]any{"bundle_build_status": state, "bundle_build_progress": reporter.current.encode(), "bundle_build_message": msg}
			if err == nil {
				updates["built_bundle_id"] = bundle.ID
			}
			return db.Model(&plan).Updates(updates).Error
		})
	}()
	return nil
}

func (s *ProvisionService) buildBundle(ctx context.Context, p store.ProvisionPlan, h loadedHost, report func(bundleStep)) (OfflineBundle, error) {
	spec := specFromPlan(&p)
	var refs []string
	if p.ClusterID != "" && p.Status != "uninstalled" {
		live, err := s.liveSystemImages(ctx, p)
		if err != nil {
			return OfflineBundle{}, err
		}
		refs = live
		pos := strings.LastIndexByte(refs[0], '/')
		spec.CNIImageRepository = refs[0][:pos]
		if err := validateCNIRepository(p.CNI, spec.CNIImageRepository); err != nil {
			return OfflineBundle{}, err
		}
	} else if spec.CNIImageRepository == "" {
		spec.CNIImageRepository = cniRepositories(spec)[0]
	}
	basis := s.priorBundle(ctx, &p, h.row)
	var cached []string
	if basis != nil {
		defer basis.file.Close()
		for digest := range basis.blocks {
			cached = append(cached, digest)
		}
	}
	if err := ctx.Err(); err != nil {
		return OfflineBundle{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	stderr, diagnostics := io.Pipe()
	tail := make(chan string, 1)
	go func() {
		defer stderr.Close()
		tail <- readBundleStderr(stderr, report)
	}()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		err := s.streamRootTo(ctx, h, bundleBuildScript(p, spec, refs, cached), writer, diagnostics)
		_ = diagnostics.Close()
		if details := <-tail; err != nil && details != "" {
			err = fmt.Errorf("%w: %s", err, details)
		}
		_ = writer.CloseWithError(err)
	}()
	bundle, err := s.receiveBundle(ctx, reader, report, basis)
	_ = reader.Close()
	cancel()
	<-finished
	return bundle, err
}

// Runs validate the plan before taking the global slot. Detect source changes
// in that interval so a concurrent switch to offline cannot launch an online run.
func (s *ProvisionService) acquireSelectedPlan(p *store.ProvisionPlan) (context.Context, func(), error) {
	ctx, release, err := s.acquire(p.ID)
	if err != nil {
		return nil, nil, err
	}
	var current store.ProvisionPlan
	if err := s.db.Select("offline_bundle_id", "updated_at").First(&current, "id = ?", p.ID).Error; err != nil {
		release()
		return nil, nil, err
	}
	if current.OfflineBundleID != p.OfflineBundleID || s.coordinator != nil && !current.UpdatedAt.Equal(p.UpdatedAt) {
		release()
		return nil, nil, errors.New("installation source changed; reload the plan and retry")
	}
	return ctx, release, nil
}

func (s *ProvisionService) configureOffline(p *store.ProvisionPlan, spec *PlanSpec) error {
	if p.OfflineBundleID == "" {
		return nil
	}
	b, err := s.bundleInfo(p.OfflineBundleID)
	if err != nil {
		return fmt.Errorf("open bound offline bundle: %w", err)
	}
	if err = b.compatible(p); err != nil {
		return err
	}
	spec.Offline = &b
	spec.CNIImageRepository = b.CNIRepository
	return nil
}

func (s *ProvisionService) BindBundle(id, key string) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx, release, err := s.acquire(id)
	if err != nil {
		return err
	}
	defer release()
	var plan store.ProvisionPlan
	if err = s.db.First(&plan, "id = ?", id).Error; err != nil {
		return err
	}
	if plan.Status == "running" || plan.TargetVersion != "" {
		return errors.New("finish the current deployment or upgrade before changing bundles")
	}
	if key == plan.OfflineBundleID {
		return nil
	}
	if key != "" {
		b, err := s.bundleInfo(key)
		if err != nil {
			return err
		}
		if err = b.compatible(&plan); err != nil {
			return err
		}
		if plan.ClusterID != "" && plan.Status != "uninstalled" {
			if err := s.checkLiveBundle(ctx, plan, b); err != nil {
				return err
			}
		}
	}
	return s.write(func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&plan).Update("offline_bundle_id", key).Error; err != nil {
				return err
			}
			if plan.Status == "checked" {
				if err := tx.Model(&plan).Update("status", "draft").Error; err != nil {
					return err
				}
				return tx.Where("plan_id = ?", id).Delete(&store.ProvisionStep{}).Error
			}
			// On an interrupted install, import the new inventory before resuming init or networking.
			if plan.ClusterID == "" && (plan.Status == "failed" || plan.Status == "canceled") {
				return tx.Model(&store.ProvisionStep{}).Where("plan_id = ? AND phase IN ?", id, []string{"preflight", "prepare", "network", "addons"}).Updates(map[string]any{"status": stepPending, "finished_at": nil, "started_at": nil}).Error
			}
			return nil
		})
	})
}

const nodeBundleDir = "/var/lib/cilikube/offline/"

func offlinePackagesScript(b *OfflineBundle) string {
	return "DIR=" + shellQuote(nodeBundleDir+b.ID) + `
echo "==> install packages from $DIR"
if [ "$PKG" = apt ]; then
  args=()
  for file in "$DIR"/packages/*.deb; do
    name=$(dpkg-deb -f "$file" Package)
    ver=$(dpkg-deb -f "$file" Version)
    old=$(dpkg-query -W -f='${db:Status-Status} ${Version}' "$name" 2>/dev/null || true)
    case "$name" in
      kubeadm|kubelet|kubectl) args+=("$file");;
      *) if [[ "$old" != installed\ * ]] || dpkg --compare-versions "${old#installed }" lt "$ver"; then args+=("$file"); fi;;
    esac
  done
  apt-mark unhold kubeadm kubelet kubectl >/dev/null 2>&1 || true
  # APT's --no-download also disables the copy method for local .deb inputs.
  # Give this invocation only local methods and an empty source/index directory.
  apt_state=$(mktemp -d)
  trap 'rm -rf -- "$apt_state"' EXIT
  mkdir -p "$apt_state/sources" "$apt_state/lists/partial" "$apt_state/methods"
  touch "$apt_state/sources.list"
  for method in copy file store; do ln -s "/usr/lib/apt/methods/$method" "$apt_state/methods/"; done
  apt-get -o "Dir::Etc::sourcelist=$apt_state/sources.list" -o "Dir::Etc::sourceparts=$apt_state/sources" \
    -o "Dir::State::lists=$apt_state/lists" -o "Dir::Bin::Methods=$apt_state/methods" \
    --no-remove --allow-downgrades -y install "${args[@]}"
  apt-mark hold kubeadm kubelet kubectl
else
  if command -v setenforce >/dev/null; then setenforce 0 || true; fi
  if [ -f /etc/selinux/config ]; then sed -i 's/^SELINUX=enforcing/SELINUX=permissive/' /etc/selinux/config; fi
  "$PKG" --noplugins --disablerepo='*' --disableexcludes=all -y install "$DIR"/packages/*.rpm
fi
` + "test \"$(kubeadm version -o short)\" = " + shellQuote("v"+b.Version) + "\ntest \"$(kubelet --version)\" = " + shellQuote("Kubernetes v"+b.Version) + "\n"
}
func offlineImagesScript(spec PlanSpec) string {
	b := spec.Offline
	var refs []string
	for _, ref := range b.Images {
		refs = append(refs, shellQuote(ref))
	}
	return `echo '==> import offline images into containerd'
local_flags=()
if [[ "$(ctr images import --help)" = *--local* ]]; then local_flags+=(--local); fi
ctr -n k8s.io images import "${local_flags[@]}" --digests --platform linux/` + map[string]string{"x86_64": "amd64", "aarch64": "arm64"}[b.Arch] + " " + shellQuote(nodeBundleDir+b.ID+"/images.tar") + "\n" +
		"required=$(kubeadm config images list --kubernetes-version " + shellQuote(spec.versionTag()) + " --image-repository " + shellQuote(spec.ImageRepository) + ")\n" +
		"for ref in $required " + strings.Join(refs, " ") + "; do crictl inspecti \"$ref\" >/dev/null || { echo \"missing offline image $ref\" >&2; exit 1; }; done\necho 'cilikube: offline images ready'\n"
}

func (r *provisionRun) stageBundle(h loadedHost, w io.Writer) error {
	b := r.spec.Offline
	dir := nodeBundleDir + b.ID
	result, err := r.s.captureRoot(r.ctx, h, "if [ -f "+dir+"/.complete ]; then echo cached; fi")
	if err != nil {
		return err
	}
	if strings.TrimSpace(result) == "cached" {
		fmt.Fprintln(w, "offline bundle already staged")
		return nil
	}
	f, err := r.s.OpenBundle(b.ID)
	if err != nil {
		return err
	}
	defer f.Close()
	sess, fp, err := r.s.dialer()(h.row.Address, h.row.Port, h.row.User, h.row.AuthKind, h.secret, r.s.expectedHostKey(h))
	if err != nil {
		return err
	}
	defer sess.Close()
	r.s.rememberHostKey(h, fp)
	transfer, ok := sess.(interface {
		RunReader(context.Context, string, io.Reader, io.Writer, io.Writer) error
	})
	if !ok {
		return errors.New("SSH transport does not support binary bundle transfer")
	}
	script := `set -euo pipefail
while IFS= read -r line; do [ "$line" != CILIKUBE_BUNDLE_DATA ] || break; done
umask 077
mkdir -p /var/lib/cilikube/offline
cd /var/lib/cilikube/offline
` + "key=" + b.ID + "\n" + `exec 9>".lock-$key"
flock -x 9
if [ -f "$key/.complete" ]; then cat >/dev/null; exit 0; fi
stage=".incoming-$key"
rm -rf -- "$stage"
mkdir "$stage"
trap 'rm -rf -- "$stage"' EXIT
cat > "$stage/bundle.tar"
` + "echo '" + b.ID + "  '\"$stage/bundle.tar\" | sha256sum -c -\n" + `tar --extract --file "$stage/bundle.tar" --directory "$stage" --no-same-owner
rm "$stage/bundle.tar"
touch "$stage/.complete"
` + "mv -T \"$stage\" " + b.ID + "\n"
	cmd := "bash -c " + shellQuote(script)
	prefix := "CILIKUBE_BUNDLE_DATA\n"
	if h.row.User != "root" {
		if h.row.AuthKind == "password" {
			cmd = "sudo -S -p '' " + cmd
			prefix = h.secret + "\n" + prefix
		} else {
			cmd = "sudo -n " + cmd
		}
	}
	fmt.Fprintf(w, "transferring %d bytes over SSH to %s\n", b.Size, h.row.Name)
	lw := &lockedWriter{w: w}
	return transfer.RunReader(r.ctx, cmd, io.MultiReader(strings.NewReader(prefix), f), lw, lw)
}
