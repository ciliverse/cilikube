package service

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
)

// Private PAX records on the builder's SSH stream. The published tar always
// contains full regular files and can be uploaded by older clients.
const bundleCopyKey = "CILIKUBE.copy"
const bundleReuseKey = "CILIKUBE.reused"
const maxBundleCopies = 4096

type bundleExtent struct{ offset, size int64 }
type bundleBasis struct {
	file   *os.File
	blocks map[string]bundleExtent
}

// Prefer this plan's known artifacts. A new plan can also seed its first
// transfer from the newest matching bundle in the shared offline library.
func (s *ProvisionService) priorBundle(ctx context.Context, p *store.ProvisionPlan, host store.ProvisionHost) *bundleBasis {
	tried := map[string]bool{}
	for _, id := range []string{p.BuiltBundleID, p.OfflineBundleID} {
		if id != "" && !tried[id] {
			tried[id] = true
			if basis := s.openBundleBasis(ctx, id); basis != nil {
				return basis
			}
		}
	}
	entries, err := os.ReadDir(s.bundleDir)
	if err != nil {
		return nil
	}
	var newest time.Time
	var candidate string
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		id, ok := strings.CutSuffix(entry.Name(), ".tar")
		if !ok || !sha256RE.MatchString(id) || tried[id] {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().After(newest) {
			continue
		}
		b, err := s.bundleInfo(id)
		if err != nil || b.compatible(p) != nil {
			continue
		}
		if (host.OS != "" && b.OS != host.OS) || (host.Arch != "" && b.Arch != host.Arch) || (host.OSVersion != "" && b.OSVersion != host.OSVersion) {
			continue
		}
		newest, candidate = info.ModTime(), id
	}
	if candidate == "" {
		return nil
	}
	return s.openBundleBasis(ctx, candidate)
}

func (s *ProvisionService) openBundleBasis(ctx context.Context, id string) *bundleBasis {
	f, err := s.OpenBundle(id)
	if err != nil {
		return nil
	}
	basis := &bundleBasis{file: f, blocks: make(map[string]bundleExtent)}
	if err := basis.index(ctx); err != nil {
		f.Close()
		return nil // Missing or damaged previous build: transfer normally.
	}
	return basis
}

type bundleContextReader struct {
	ctx   context.Context
	input io.Reader
}

func (r bundleContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}

func (b *bundleBasis) index(ctx context.Context) error {
	tr := tar.NewReader(b.file)
	manifest, _, err := readBundleManifest(tr)
	if err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		digest, ok := manifest.Files[h.Name]
		if !ok || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > MaxBundleBytes {
			return fmt.Errorf("invalid previous member %q", h.Name)
		}
		start, err := b.file.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, bundleContextReader{ctx, tr}); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != digest {
			return fmt.Errorf("damaged previous member %q", h.Name)
		}
		b.blocks[digest] = bundleExtent{start, h.Size}
		delete(manifest.Files, h.Name)
		if h.Name == "images.tar" {
			if err := b.indexLayers(ctx, start, h.Size); err != nil {
				return err
			}
		}
	}
	if len(manifest.Files) != 0 {
		return fmt.Errorf("incomplete previous bundle")
	}
	return nil
}

// Index large OCI blobs separately: changing one image can move every other
// layer in images.tar without changing their contents.
func (b *bundleBasis) indexLayers(ctx context.Context, start, size int64) error {
	section := io.NewSectionReader(b.file, start, size)
	tr := tar.NewReader(section)
	for len(b.blocks) < maxBundleCopies {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		digest, ok := strings.CutPrefix(strings.TrimPrefix(h.Name, "./"), "blobs/sha256/")
		if !ok || h.Typeflag != tar.TypeReg || h.Size < 64<<10 || !sha256RE.MatchString(digest) {
			continue
		}
		pos, err := section.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, bundleContextReader{ctx, tr}); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) == digest {
			b.blocks[digest] = bundleExtent{start + pos, h.Size}
		}
	}
	return nil
}

type bundleCopy struct {
	At   int64  `json:"at"`
	Hash string `json:"hash"`
}

// Assemble a regular file with literal bytes from SSH and read-only sections
// of the previous bundle. The caller hashes the reconstructed file as usual.
func (b *bundleBasis) member(h *tar.Header, wire io.Reader) (io.Reader, int64, error) {
	raw, delta := h.PAXRecords[bundleCopyKey]
	if !delta {
		return wire, h.Size, nil
	}
	var copies []bundleCopy
	if b == nil || len(raw) > 512<<10 || json.Unmarshal([]byte(raw), &copies) != nil || len(copies) == 0 || len(copies) > maxBundleCopies {
		return nil, 0, fmt.Errorf("invalid reuse instructions for %s", h.Name)
	}
	parts := make([]io.Reader, 0, 2*len(copies)+1)
	var position int64
	left := h.Size
	for _, cp := range copies {
		extent, ok := b.blocks[cp.Hash]
		if !ok || cp.At < position || cp.At-position > left || cp.At > MaxBundleBytes-extent.size {
			return nil, 0, fmt.Errorf("invalid cached range for %s", h.Name)
		}
		if n := cp.At - position; n > 0 {
			parts = append(parts, io.LimitReader(wire, n))
			left -= n
		}
		parts = append(parts, io.NewSectionReader(b.file, extent.offset, extent.size))
		position = cp.At + extent.size
	}
	if position > MaxBundleBytes-left {
		return nil, 0, fmt.Errorf("reconstructed %s exceeds size limit", h.Name)
	}
	parts = append(parts, io.LimitReader(wire, left))
	return io.MultiReader(parts...), position + left, nil
}
