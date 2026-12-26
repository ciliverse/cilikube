package service

import (
	"bufio"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// These stages are ordered because SSH delivers stdout and stderr independently.
var bundleStages = []string{"reference", "packages", "images", "export", "checksum", "transfer", "save"}

type bundleStep struct {
	Stage          string `json:"stage"`
	Done           int64  `json:"done"`
	Total          int64  `json:"total"`
	Item           string `json:"item,omitempty"`
	Repairing      bool   `json:"repairing,omitempty"`
	ReceivedBytes  int64  `json:"received_bytes,omitempty"`
	ReusedBytes    int64  `json:"reused_bytes,omitempty"`
	BytesPerSecond int64  `json:"bytes_per_second,omitempty"`
	Seconds        int64  `json:"transfer_seconds,omitempty"`
}

type BundleBuildProgress struct {
	bundleStep
	Host string `json:"host"`
}

func (p BundleBuildProgress) encode() string {
	raw, _ := json.Marshal(p)
	return string(raw)
}

// Keep the latest sample for the terminal update. Limit periodic SQLite writes
// during large transfers, but publish every stage transition immediately.
type bundleReporter struct {
	mu        sync.Mutex
	current   BundleBuildProgress
	lastWrite time.Time
	persist   func(string) error
}

func (r *bundleReporter) report(step bundleStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.current.bundleStep
	if step == old || (step.Stage != old.Stage && slices.Index(bundleStages, step.Stage) < slices.Index(bundleStages, old.Stage)) {
		return
	}
	r.current.bundleStep = step
	newItem := step.Stage == "images" && (step.Item != old.Item || step.Repairing != old.Repairing)
	firstMeasure := (old.Total == 0 && step.Total > 0) || (old.Done == 0 && step.Done > 0)
	if old.Stage == step.Stage && !newItem && !firstMeasure && time.Since(r.lastWrite) < time.Second {
		return
	}
	if r.persist(r.current.encode()) == nil {
		r.lastWrite = time.Now()
	}
}

const progressPrefix = "CILIKUBE_PROGRESS\t"

func remoteBundleStep(line string) (bundleStep, bool) {
	fields := strings.Split(strings.TrimPrefix(line, progressPrefix), "\t")
	if len(fields) != 4 {
		return bundleStep{}, false
	}
	done, e1 := strconv.ParseInt(fields[1], 10, 64)
	total, e2 := strconv.ParseInt(fields[2], 10, 64)
	if e1 != nil || e2 != nil || done < 0 || total < 0 || (total > 0 && done > total) {
		return bundleStep{}, false
	}
	stage, item := fields[0], fields[3]
	switch stage {
	case "packages", "export":
		if item != "" || total != 0 {
			return bundleStep{}, false
		}
	case "images", "repair":
		if (item != "" && !bundleImageRE.MatchString(item)) || total > 256 {
			return bundleStep{}, false
		}
	case "checksum":
		if item != "" && item != "images.tar" && !bundleMemberRE.MatchString(item) {
			return bundleStep{}, false
		}
	default:
		return bundleStep{}, false
	}
	step := bundleStep{Stage: stage, Done: done, Total: total, Item: item}
	if stage == "repair" {
		if item == "" {
			return bundleStep{}, false
		}
		step.Stage, step.Repairing = "images", true
	}
	return step, true
}

var bundleLogURL = regexp.MustCompile(`(?i)(?:https?|ftp)://[^[:space:]]+`)

// Always drain stderr, even if a tool emits one very long line. Only structured
// builder events become UI data. Keep a bounded diagnostic tail for failures.
func readBundleStderr(src io.Reader, report func(bundleStep)) string {
	reader := bufio.NewReader(src)
	var tail, stage, item string
	for {
		part, partial, err := reader.ReadLine()
		if err != nil {
			break
		}
		if partial {
			for partial && err == nil {
				_, partial, err = reader.ReadLine()
			}
			continue
		}
		line := string(part)
		if strings.HasPrefix(line, progressPrefix) {
			if step, ok := remoteBundleStep(line); ok {
				if step.Stage != stage || (step.Stage == "images" && step.Item != item) {
					tail = ""
				}
				stage, item = step.Stage, step.Item
				report(step)
			}
		} else if strings.TrimSpace(line) != "" {
			line = bundleLogURL.ReplaceAllString(line, "[URL]")
			tail = trimText(tail+"\n"+redactSecrets(line), 1200)
		}
	}
	return strings.TrimSpace(tail)
}
