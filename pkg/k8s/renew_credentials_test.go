package k8s

import (
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

func TestMergeKubeadmCredentials(t *testing.T) {
	config := `apiVersion: v1
kind: Config
current-context: admin@lab
contexts:
- name: admin@lab
  context: {cluster: lab, user: kubernetes-admin}
clusters:
- name: lab
  cluster: {server: "https://lb.example:6443", certificate-authority-data: Y2E=}
users:
- name: kubernetes-admin
  user: {client-certificate-data: b2xk, client-key-data: a2V5}
`
	renewed := strings.NewReplacer("lb.example", "cp1", "b2xk", "bmV3").Replace(config)
	merged, err := mergeKubeadmCredentials([]byte(config), []byte(renewed))
	if err != nil {
		t.Fatal(err)
	}
	got, err := clientcmd.Load(merged)
	if err != nil || string(got.AuthInfos["kubernetes-admin"].ClientCertificateData) != "new" || got.Clusters["lab"].Server != "https://lb.example:6443" {
		t.Fatal("renewal must preserve the configured endpoint")
	}
	if _, err := mergeKubeadmCredentials([]byte(config), []byte(strings.Replace(renewed, "Y2E=", "b3RoZXI=", 1))); err == nil {
		t.Fatal("accepted different CA")
	}
	if out, err := mergeKubeadmCredentials([]byte(strings.ReplaceAll(config, "kubernetes-admin", "custom")), []byte(renewed)); err != nil || out != nil {
		t.Fatal("changed custom credentials")
	}
}
