//go:build ignore

// Build only in the temporary external-snapshotter module. No storage is accessed.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"sigs.k8s.io/yaml"
)

type fixture struct {
	csi.UnimplementedIdentityServer
	csi.UnimplementedControllerServer
}

func (f *fixture) GetPluginInfo(context.Context, *csi.GetPluginInfoRequest) (*csi.GetPluginInfoResponse, error) {
	return &csi.GetPluginInfoResponse{Name: "test.csi.example.org", VendorVersion: "v1.0.0"}, nil
}
func (f *fixture) Probe(context.Context, *csi.ProbeRequest) (*csi.ProbeResponse, error) {
	return &csi.ProbeResponse{Ready: wrapperspb.Bool(true)}, nil
}
func (f *fixture) GetPluginCapabilities(context.Context, *csi.GetPluginCapabilitiesRequest) (*csi.GetPluginCapabilitiesResponse, error) {
	return &csi.GetPluginCapabilitiesResponse{Capabilities: []*csi.PluginCapability{
		{Type: &csi.PluginCapability_Service_{Service: &csi.PluginCapability_Service{Type: csi.PluginCapability_Service_CONTROLLER_SERVICE}}},
	}}, nil
}
func (f *fixture) ControllerGetCapabilities(context.Context, *csi.ControllerGetCapabilitiesRequest) (*csi.ControllerGetCapabilitiesResponse, error) {
	return &csi.ControllerGetCapabilitiesResponse{Capabilities: []*csi.ControllerServiceCapability{
		{Type: &csi.ControllerServiceCapability_Rpc{Rpc: &csi.ControllerServiceCapability_RPC{Type: csi.ControllerServiceCapability_RPC_CREATE_DELETE_SNAPSHOT}}},
	}}, nil
}
func (f *fixture) CreateSnapshot(_ context.Context, req *csi.CreateSnapshotRequest) (*csi.CreateSnapshotResponse, error) {
	if req.SourceVolumeId != "omitted-fixture-secret" || req.Name == "" {
		return nil, fmt.Errorf("unexpected volume")
	}
	fmt.Println("verified CreateSnapshot from local fixture")
	return &csi.CreateSnapshotResponse{Snapshot: &csi.Snapshot{SnapshotId: "simulated-" + req.Name, SourceVolumeId: req.SourceVolumeId, CreationTime: timestamppb.Now(), SizeBytes: 10 << 30, ReadyToUse: true}}, nil
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--crds" {
		// Include the group snapshot CRDs expected by external-snapshotter v8.
		files, err := filepath.Glob("client/config/crd/*snapshot.storage.k8s.io_*.yaml")
		if err != nil || len(files) != 6 {
			panic("expected six upstream snapshot CRDs")
		}
		encoder := json.NewEncoder(os.Stdout)
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				panic(err)
			}
			doc, err := yaml.YAMLToJSON(raw)
			if err != nil {
				panic(err)
			}
			if err := encoder.Encode(json.RawMessage(doc)); err != nil {
				panic(err)
			}
		}
		return
	}
	l, err := net.Listen("unix", "fixture-csi.sock")
	if err != nil {
		panic(err)
	}
	s := grpc.NewServer()
	f := &fixture{}
	csi.RegisterIdentityServer(s, f)
	csi.RegisterControllerServer(s, f)
	if err = s.Serve(l); err != nil {
		panic(err)
	}
}
