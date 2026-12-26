package k8s

import (
	"bytes"
	"fmt"

	"k8s.io/client-go/tools/clientcmd"
)

// RenewKubeadmCredentials refreshes the imported admin identity in place, keeping
// any endpoint, proxy or context changes made since the cluster was installed.
func (cm *ClusterManager) RenewKubeadmCredentials(id string, renewed []byte) error {
	cm.lock.Lock()
	defer cm.lock.Unlock()
	cluster, err := cm.GetClusterDetailFromDB(id)
	if err != nil {
		return err
	}
	data, err := mergeKubeadmCredentials(cluster.KubeconfigData, renewed)
	if err != nil || data == nil {
		return err
	}
	cluster.KubeconfigData = data
	return cm.saveUpdatedClusterLocked(cluster, cluster.Name, true)
}

func mergeKubeadmCredentials(saved, renewed []byte) ([]byte, error) {
	current, err := clientcmd.Load(saved)
	if err != nil {
		return nil, fmt.Errorf("invalid stored kubeconfig")
	}
	fresh, err := clientcmd.Load(renewed)
	if err != nil {
		return nil, fmt.Errorf("invalid renewed admin.conf")
	}
	ctx := fresh.Contexts[fresh.CurrentContext]
	if ctx == nil {
		return nil, fmt.Errorf("admin.conf has no current context")
	}
	user := fresh.AuthInfos[ctx.AuthInfo]
	ca := fresh.Clusters[ctx.Cluster]
	if user == nil || len(user.ClientCertificateData) == 0 || len(user.ClientKeyData) == 0 || ca == nil || len(ca.CertificateAuthorityData) == 0 {
		return nil, fmt.Errorf("admin.conf has no embedded kubeadm identity")
	}
	old := current.AuthInfos[ctx.AuthInfo]
	if old == nil || len(old.ClientCertificateData) == 0 || len(old.ClientKeyData) == 0 {
		return nil, nil
	}
	// Only replace a credential associated with the same cluster CA.
	matched := false
	for _, c := range current.Contexts {
		if c == nil || c.AuthInfo != ctx.AuthInfo {
			continue
		}
		matched = true
		target := current.Clusters[c.Cluster]
		if target == nil || !bytes.Equal(target.CertificateAuthorityData, ca.CertificateAuthorityData) {
			return nil, fmt.Errorf("stored CA differs from admin.conf for %s", ctx.AuthInfo)
		}
	}
	if !matched || (bytes.Equal(old.ClientCertificateData, user.ClientCertificateData) && bytes.Equal(old.ClientKeyData, user.ClientKeyData)) {
		return nil, nil
	}
	old.ClientCertificateData, old.ClientKeyData = user.ClientCertificateData, user.ClientKeyData
	return clientcmd.Write(*current)
}
