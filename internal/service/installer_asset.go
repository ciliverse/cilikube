package service

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// minikubeAsset is the upstream binary for this OS and the path it should be installed to.
// Windows copies into the download directory so the step does not need an elevated install.
func minikubeAsset(goos, goarch, downloadDir string) (url, fileName, installPath string, err error) {
	const release = "latest"
	base := "https://github.com/kubernetes/minikube/releases/" + release + "/download/"
	switch goos {
	case "linux", "darwin":
		if goarch != "amd64" && goarch != "arm64" {
			return "", "", "", fmt.Errorf("unsupported OS/Arch combination: %s/%s", goos, goarch)
		}
		fileName = fmt.Sprintf("minikube-%s-%s", goos, goarch)
		return base + fileName, fileName, "/usr/local/bin/minikube", nil
	case "windows":
		if goarch != "amd64" && goarch != "arm64" {
			return "", "", "", fmt.Errorf("unsupported OS/Arch combination: %s/%s", goos, goarch)
		}
		fileName = fmt.Sprintf("minikube-windows-%s.exe", goarch)
		if downloadDir == "" {
			downloadDir = "."
		}
		return base + fileName, fileName, filepath.Join(downloadDir, "minikube.exe"), nil
	default:
		return "", "", "", fmt.Errorf("unsupported OS/Arch combination: %s/%s", goos, goarch)
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
