package k8s

import (
	"bytes"
	"sort"
)

// ReconcileShared refreshes only changed clients. Building a client here
// must not do network I/O; one offline cluster cannot block every API route.
func (cm *ClusterManager) ReconcileShared(preferred string) error {
	if !cm.shared {
		return nil
	}
	cm.lock.Lock()
	defer cm.lock.Unlock()
	clusters, err := cm.store.GetAllClusters()
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(clusters))
	names := make(map[string]string, len(clusters))
	changed := false
	for _, cluster := range clusters {
		id := cluster.ID
		live[id], names[cluster.Name] = true, id
		previous, ok := cm.clientInfo[id]
		if !ok || !bytes.Equal(previous.KubeconfigData, cluster.KubeconfigData) {
			cm.stopInformersForCluster(id)
			delete(cm.clients, id)
			cm.addClientLocked(id, cluster.Name, cluster.KubeconfigData, "database", cluster.Environment, "")
			changed = true
		}
		cm.clientInfo[id] = cluster
		info := cm.statusCache[id]
		info.Name, info.Environment = cluster.Name, cluster.Environment
		if cluster.Version != "" {
			info.Version = cluster.Version
		}
		cm.statusCache[id] = info
	}
	for id := range cm.clientInfo {
		if live[id] {
			continue
		}
		cm.stopInformersForCluster(id)
		delete(cm.clientInfo, id)
		delete(cm.statusCache, id)
		delete(cm.clients, id)
	}
	cm.nameToID = names
	if cm.clients[preferred] == nil {
		preferred = ""
		ids := make([]string, 0, len(cm.clients))
		for id := range cm.clients {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		if len(ids) > 0 {
			preferred = ids[0]
		}
	}
	if cm.activeClientID != preferred || cm.activeClient != cm.clients[preferred] {
		if cm.activeClientID != "" {
			cm.stopInformersForCluster(cm.activeClientID)
		}
		cm.activeClientID, cm.activeClient = preferred, cm.clients[preferred]
		if preferred != "" {
			cm.startInformersForCluster(preferred, cm.activeClient)
		}
	}
	if changed {
		go cm.RefreshAllClusterStatus()
	}
	return nil
}
