package service

import (
	"bytes"

	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

const renewalState = "/etc/kubernetes/pki/.cilikube-renewal"
const certificateCheckScript = scriptHeader + `if [ -d ` + renewalState + ` ]; then echo cilikube-renewal-pending; fi
kubeadm certs check-expiration -o json
`

type certExpiration struct {
	Name     string    `json:"name"`
	Expires  time.Time `json:"expirationDate"`
	External bool      `json:"externallyManaged"`
	Missing  bool      `json:"missing"`
}

type certCheck struct {
	earliest     certExpiration
	due, pending bool
}

func (r *provisionRun) checkCertificates(h loadedHost, days int) (certCheck, error) {
	var buf bytes.Buffer
	if err := r.s.streamRoot(r.ctx, h, certificateCheckScript, &buf); err != nil {
		return certCheck{}, err
	}
	return parseCertCheck(buf.String(), r.s.clock(), days)
}

func parseCertCheck(out string, now time.Time, days int) (certCheck, error) {
	var report struct {
		Certificates           []certExpiration
		CertificateAuthorities []certExpiration
	}
	// kubeadm can precede the JSON object with informational lines.
	lines := strings.Split(out, "\n")
	check := certCheck{}
	for i, line := range lines {
		if line == "cilikube-renewal-pending" {
			check.pending = true
		}
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			if err := json.Unmarshal([]byte(strings.Join(lines[i:], "\n")), &report); err != nil {
				return check, fmt.Errorf("read kubeadm expiration report: %w", err)
			}
			break
		}
	}
	if len(report.Certificates) == 0 || len(report.CertificateAuthorities) == 0 {
		return check, fmt.Errorf("kubeadm returned an incomplete expiration report")
	}
	limit := now.AddDate(0, 0, days)
	for _, ca := range report.CertificateAuthorities {
		if ca.Missing || ca.Expires.IsZero() || !ca.Expires.After(limit) {
			return check, fmt.Errorf("CA %s is missing or expires within %d days; administrator action required", ca.Name, days)
		}
	}
	for _, cert := range report.Certificates {
		// kubeadm only creates super-admin.conf during init, not on joining control planes.
		if cert.Missing && cert.Name == "super-admin.conf" {
			continue
		}
		if cert.Missing || cert.Expires.IsZero() {
			return check, fmt.Errorf("missing kubeadm certificate %s", cert.Name)
		}
		if check.earliest.Expires.IsZero() || cert.Expires.Before(check.earliest.Expires) {
			check.earliest = cert
		}
		if !cert.Expires.After(limit) {
			if cert.External {
				return check, fmt.Errorf("%s requires renewal by its external CA", cert.Name)
			}
			check.due = true
		}
	}
	if check.earliest.Expires.IsZero() {
		return check, fmt.Errorf("no control-plane certificates found")
	}
	return check, nil
}

func localKubectl(port int) string {
	return fmt.Sprintf("kubectl --kubeconfig=/etc/kubernetes/admin.conf --server=https://127.0.0.1:%d --tls-server-name=kubernetes --request-timeout=5s", port)
}

// The marker survives an interrupted SSH session, including a failed update of the
// imported credentials. Kubelet recreates each stopped static container from its manifest.
func renewCertificatesScript(port int) string {
	return scriptHeader + `umask 077
STATE=` + renewalState + `
exec 9>/run/cilikube-cert-renewal.lock
flock -w 10 9
systemctl is-active --quiet kubelet
crictl info >/dev/null
mkdir -p "$STATE"
if [ ! -e "$STATE/renewed" ]; then
  if cmp -s /etc/kubernetes/admin.conf /root/.kube/config; then
    sha256sum /root/.kube/config > "$STATE/root-config.sha256"
  fi
  kubeadm certs renew all
  touch "$STATE/renewed"
fi
if [ -s "$STATE/root-config.sha256" ] && sha256sum --status -c "$STATE/root-config.sha256"; then
  install -m 600 /etc/kubernetes/admin.conf /root/.kube/.cilikube-config.tmp
  mv -f /root/.kube/.cilikube-config.tmp /root/.kube/config
fi
running_container() {
  crictl ps --label io.kubernetes.pod.namespace=kube-system --label "io.kubernetes.container.name=$1" -q
}
for component in etcd kube-apiserver kube-controller-manager kube-scheduler kube-vip; do
  if [ "$component" = kube-vip ] && [ ! -f /etc/kubernetes/manifests/kube-vip.yaml ]; then continue; fi
  if [ -e "$STATE/reloaded-$component" ]; then continue; fi
  old=$(running_container "$component")
  if [ -n "$old" ]; then crictl stop "$old" >/dev/null; fi
  for attempt in $(seq 1 90); do
    current=$(running_container "$component")
    if [ -n "$current" ] && [ "$old" != "$current" ]; then break; fi
    sleep 2
  done
  if [ -z "$current" ] || [ "$current" = "$old" ]; then echo "$component did not restart" >&2; exit 1; fi
  touch "$STATE/reloaded-$component"
done
local_api() { ` + localKubectl(port) + ` "$@"; }
for attempt in $(seq 1 60); do
  if local_api get --raw=/readyz >/dev/null 2>&1; then
    statuses=$(local_api -n kube-system get pods -o 'jsonpath={range .items[*].status.containerStatuses[*]}{.containerID}{" "}{.ready}{"\n"}{end}') || statuses=""
    healthy=true
    for marker in "$STATE"/reloaded-*; do
      current=$(running_container "${marker##*/reloaded-}")
      if [ -z "$current" ] || ! grep -Fxq "containerd://$current true" <<< "$statuses"; then healthy=false; break; fi
    done
    if "$healthy"; then exit 0; fi
  fi
  sleep 3
done
echo "local control plane did not become ready after renewal" >&2
exit 1
`
}

func (r *provisionRun) maintainCertificates(days int) (string, error) {
	checks := make([]certCheck, len(r.cps))
	needsRenewal := false
	for i, h := range r.cps {
		check, err := r.checkCertificates(h, days)
		if err != nil {
			return "", fmt.Errorf("%s: %w", h.row.Name, err)
		}
		checks[i] = check
		needsRenewal = needsRenewal || check.due || check.pending
	}
	// Check every local API before disrupting a member of a stacked etcd cluster.
	if needsRenewal && len(r.cps) > 1 {
		for i, h := range r.cps {
			// An interrupted member must be allowed to recover, provided its peers are healthy.
			if checks[i].pending {
				continue
			}
			if _, err := r.s.captureRoot(r.ctx, h, localKubectl(r.spec.APIPort)+" get --raw=/readyz"); err != nil {
				return "", fmt.Errorf("%s readiness: %w", h.row.Name, err)
			}
		}
	}
	// Finish an interrupted member before touching another healthy one.
	order := make([]int, 0, len(checks))
	for i, check := range checks {
		if check.pending {
			order = append(order, i)
		}
	}
	for i, check := range checks {
		if !check.pending {
			order = append(order, i)
		}
	}
	var results []string
	for _, i := range order {
		h := r.cps[i]
		check := checks[i]
		action := "checked"
		if check.due || check.pending {
			var err error
			check, err = r.renewHostCertificates(h, days)
			if err != nil {
				return "", fmt.Errorf("%s: %w", h.row.Name, err)
			}
			action = "renewed"
		}
		results = append(results, fmt.Sprintf("%s: %s · %s · %s", h.row.Name, action, check.earliest.Name, check.earliest.Expires.UTC().Format(time.RFC3339)))
	}
	return strings.Join(results, "\n"), nil
}

func (r *provisionRun) renewHostCertificates(h loadedHost, days int) (certCheck, error) {
	if _, err := r.s.captureRoot(r.ctx, h, renewCertificatesScript(r.spec.APIPort)); err != nil {
		return certCheck{}, err
	}
	check, err := r.checkCertificates(h, days)
	if err != nil {
		return check, err
	}
	if check.due {
		return check, fmt.Errorf("%s is still within the renewal threshold", check.earliest.Name)
	}
	if h.row.ID == r.cps[0].row.ID && r.plan.ClusterID != "" {
		conf, err := r.adminConfig(io.Discard)
		if err != nil {
			return check, err
		}
		if r.s.renewKubeconfig == nil {
			return check, fmt.Errorf("cluster service unavailable for credential sync")
		}
		if err := r.s.renewKubeconfig(r.plan.ClusterID, []byte(conf)); err != nil {
			return check, fmt.Errorf("update imported credentials: %w", err)
		}
	}
	_, err = r.s.captureRoot(r.ctx, h, "rm -rf -- "+renewalState)
	return check, err
}
