package service

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"

	"golang.org/x/mod/modfile"
)

// SummaryService struct no longer holds client field
type SummaryService struct {
	// No longer need client kubernetes.Interface field
}

func NewSummaryService() *SummaryService {
	return &SummaryService{}
}

// Use remainingItemCount when supplied. Otherwise walk the same snapshot
// in bounded pages, without treating a failed read as a count of one.
func countResources[T runtime.Object](list func(context.Context, metav1.ListOptions) (T, error)) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		opts := metav1.ListOptions{Limit: 1}
		total := 0
		for {
			rows, err := list(ctx, opts)
			if err != nil {
				return 0, err
			}
			info, err := meta.ListAccessor(rows)
			if err != nil {
				return 0, err
			}
			total += meta.LenList(rows)
			if left := info.GetRemainingItemCount(); left != nil {
				return total + int(*left), nil
			}
			if info.GetContinue() == "" {
				return total, nil
			}
			if info.GetContinue() == opts.Continue {
				return 0, fmt.Errorf("summary cursor did not advance")
			}
			opts.Continue = info.GetContinue()
			opts.Limit = 250
		}
	}
}

func (s *SummaryService) GetResourceSummary(parent context.Context, clientSet kubernetes.Interface) (*models.ResourceSummary, map[string]error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	summary := &models.ResourceSummary{}
	errs := make(map[string]error)
	checks := []struct {
		name   string
		target **int
		read   func(context.Context) (int, error)
	}{
		{"nodes", &summary.Nodes, countResources(clientSet.CoreV1().Nodes().List)},
		{"namespaces", &summary.Namespaces, countResources(clientSet.CoreV1().Namespaces().List)},
		{"pods", &summary.Pods, countResources(clientSet.CoreV1().Pods("").List)},
		{"deployments", &summary.Deployments, countResources(clientSet.AppsV1().Deployments("").List)},
		{"services", &summary.Services, countResources(clientSet.CoreV1().Services("").List)},
		{"persistentVolumes", &summary.PersistentVolumes, countResources(clientSet.CoreV1().PersistentVolumes().List)},
		{"pvcs", &summary.Pvcs, countResources(clientSet.CoreV1().PersistentVolumeClaims("").List)},
		{"statefulSets", &summary.StatefulSets, countResources(clientSet.AppsV1().StatefulSets("").List)},
		{"daemonSets", &summary.DaemonSets, countResources(clientSet.AppsV1().DaemonSets("").List)},
		{"configMaps", &summary.ConfigMaps, countResources(clientSet.CoreV1().ConfigMaps("").List)},
		{"secrets", &summary.Secrets, countResources(clientSet.CoreV1().Secrets("").List)},
		{"ingresses", &summary.Ingresses, countResources(clientSet.NetworkingV1().Ingresses("").List)},
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 4)
	for _, check := range checks {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			n, err := check.read(ctx)
			if err != nil {
				mu.Lock()
				errs[check.name] = err
				mu.Unlock()
				return
			}
			*check.target = &n
		}()
	}
	wg.Wait()
	return summary, errs
}

// --- New Function to get Backend Dependencies ---

// BackendDependency represents a single Go module dependency.
type BackendDependency struct {
	Path    string `json:"path"`    // Module path (e.g., github.com/gin-gonic/gin)
	Version string `json:"version"` // Module version (e.g., v1.9.1)
}

// GetBackendDependencies reads and parses the go.mod file to list direct dependencies.
func (s *SummaryService) GetBackendDependencies() ([]BackendDependency, error) {
	// Find go.mod relative to the running executable or use a known path
	// This assumes go.mod is at the project root relative to where the binary runs.
	// Adjust this path if your structure is different or use env vars.
	modPath := "go.mod" // Adjust if needed, e.g., get from os.Getwd() or config
	if _, err := os.Stat(modPath); os.IsNotExist(err) {
		// Attempt to find it relative to executable path (might be needed in containers)
		exePath, err := os.Executable()
		if err == nil {
			modPath = filepath.Join(filepath.Dir(exePath), "go.mod")
			if _, err := os.Stat(modPath); os.IsNotExist(err) {
				log.Printf("go.mod not found at default path or executable path: %s", filepath.Join(filepath.Dir(exePath), "go.mod"))
				return nil, err // Or return empty list?
			}
		} else {
			log.Printf("go.mod not found at default path and failed to get executable path: %v", err)
			return nil, err // Or return empty list?
		}
	}

	goModBytes, err := os.ReadFile(modPath)
	if err != nil {
		log.Printf("Error reading go.mod file at %s: %v", modPath, err)
		return nil, err
	}

	modFile, err := modfile.Parse(modPath, goModBytes, nil)
	if err != nil {
		log.Printf("Error parsing go.mod file at %s: %v", modPath, err)
		// Fallback to simpler parsing if modfile fails (less robust)
		return parseGoModSimple(goModBytes)
	}

	dependencies := []BackendDependency{}
	for _, req := range modFile.Require {
		// We only care about direct dependencies (not Indirect)
		if !req.Indirect {
			dependencies = append(dependencies, BackendDependency{
				Path:    req.Mod.Path,
				Version: req.Mod.Version,
			})
		}
	}

	return dependencies, nil
}

// Simple fallback parser if golang.org/x/mod/modfile fails or is not used
func parseGoModSimple(goModBytes []byte) ([]BackendDependency, error) {
	dependencies := []BackendDependency{}
	scanner := bufio.NewScanner(strings.NewReader(string(goModBytes)))
	inRequireBlock := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "require (" {
			inRequireBlock = true
			continue
		}
		if line == ")" && inRequireBlock {
			inRequireBlock = false
			continue
		}
		if inRequireBlock && line != "" && !strings.HasPrefix(line, "//") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				// Check for // indirect comment
				isIndirect := false
				if len(parts) > 2 && parts[len(parts)-1] == "indirect" && parts[len(parts)-2] == "//" {
					isIndirect = true
				}
				if !isIndirect {
					dependencies = append(dependencies, BackendDependency{
						Path:    parts[0],
						Version: parts[1],
					})
				}
			}
		} else if strings.HasPrefix(line, "require") && !inRequireBlock { // Single line require
			parts := strings.Fields(line)
			if len(parts) == 3 { // require module version
				dependencies = append(dependencies, BackendDependency{
					Path:    parts[1],
					Version: parts[2],
				})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		log.Printf("Error scanning go.mod content: %v", err)
		return nil, err
	}
	return dependencies, nil
}
