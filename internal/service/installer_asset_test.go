package service

import "testing"

func TestMinikubeAssetWindows(t *testing.T) {
	url, fileName, installPath, err := minikubeAsset("windows", "amd64", `C:\tmp`)
	if err != nil {
		t.Fatal(err)
	}
	if fileName != "minikube-windows-amd64.exe" {
		t.Fatalf("file = %s", fileName)
	}
	if url == "" || installPath == "" {
		t.Fatalf("url=%q path=%q", url, installPath)
	}
}

func TestMinikubeAssetRejectsUnknown(t *testing.T) {
	if _, _, _, err := minikubeAsset("plan9", "amd64", "/tmp"); err == nil {
		t.Fatal("expected error")
	}
}
