package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ciliverse/cilikube"
	"golang.org/x/mod/semver"
)

// Entries are self-contained HTML. Files are never exposed through a
// catch-all filesystem route. Only the declared entry can be opened.
type PluginManifest struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Title               string   `json:"title"`
	TitleZh             string   `json:"titleZh"`
	Entry               string   `json:"entry"`
	Version             string   `json:"version"`
	MinVersion          string   `json:"minVersion"`
	MaxVersionExclusive string   `json:"maxVersionExclusive"`
	MinRole             string   `json:"minRole"`
	Permissions         []string `json:"permissions"`
	Resources           []string `json:"resources"`
	Enabled             *bool    `json:"enabled,omitempty"`
}

type Plugin struct {
	PluginManifest
	Digest string `json:"digest"`
	Legacy bool   `json:"legacy"`
}

func (p Plugin) allowed(role string) bool {
	switch p.MinRole {
	case "admin":
		return role == "admin"
	case "editor":
		return role == "admin" || role == "editor"
	case "viewer":
		return role != ""
	}
	return false
}

var pluginID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var pluginEntry = regexp.MustCompile(`^([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-][a-zA-Z0-9._-]*\.html$`)

const pluginHTMLLimit = 512 << 10
const pluginJSONLimit = 16 << 10

func pluginFile(dir *os.Root, path string, limit int64) ([]byte, error) {
	if !fs.ValidPath(path) || !filepath.IsLocal(path) {
		return nil, fs.ErrInvalid
	}
	// os.Root also contains concurrent link changes within the plugin root.
	var prefix string
	for _, part := range strings.Split(path, "/") {
		prefix = filepath.Join(prefix, part)
		fi, err := dir.Lstat(prefix)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return nil, fs.ErrInvalid
		}
		if prefix == filepath.FromSlash(path) && (!fi.Mode().IsRegular() || fi.Size() < 1 || fi.Size() > limit) {
			return nil, fs.ErrInvalid
		}
	}
	f, err := dir.Open(prefix)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit || !utf8.Valid(b) || len(b) == 0 {
		return nil, fs.ErrInvalid
	}
	return b, nil
}

func pluginVersion(s string) string {
	if s == "" || len(s) > 64 {
		return ""
	}
	v := "v" + strings.TrimPrefix(s, "v")
	if strings.Count(strings.SplitN(strings.SplitN(v, "-", 2)[0], "+", 2)[0], ".") != 2 || !semver.IsValid(v) {
		return ""
	}
	return v
}

func manifestProblem(m *PluginManifest, id string, resources *ResourceServiceFactory, version string) string {
	if m.ID == "" {
		m.ID = id
	}
	if m.Name == "" {
		m.Name = id
	}
	if m.Entry == "" {
		m.Entry = "index.html"
	}
	if m.MinRole == "" {
		m.MinRole = "viewer"
	}
	if m.Permissions == nil {
		m.Permissions = []string{}
	}
	if m.Resources == nil {
		m.Resources = []string{}
	}
	if m.ID != id || len(m.Entry) > 160 || !pluginEntry.MatchString(m.Entry) || strings.Contains(m.Entry, "..") {
		return "invalid_manifest"
	}
	for _, v := range []string{m.Name, m.Title, m.TitleZh} {
		if len(v) > 256 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return "invalid_manifest"
		}
	}
	if m.MinRole != "viewer" && m.MinRole != "editor" && m.MinRole != "admin" {
		return "permissions"
	}
	for i, perm := range m.Permissions {
		if (perm != "context:cluster" && perm != "context:resource" && perm != "script:inline") || slices.Contains(m.Permissions[:i], perm) {
			return "permissions"
		}
	}
	for i, name := range m.Resources {
		if !pluginID.MatchString(name) || slices.Contains(m.Resources[:i], name) || (resources != nil && resources.GetService(name) == nil) {
			return "resources"
		}
	}
	if m.Version == "" && m.MinVersion == "" && m.MaxVersionExclusive == "" {
		// Old manifests remain readable as static pages, with no implicit
		// script or context permission.
		if len(m.Permissions) > 0 {
			return "version"
		}
		return ""
	}
	min, max, host := pluginVersion(m.MinVersion), pluginVersion(m.MaxVersionExclusive), pluginVersion(version)
	if pluginVersion(m.Version) == "" || min == "" || max == "" || semver.Compare(min, max) >= 0 {
		return "version"
	}
	if host == "" || semver.Compare(host, min) < 0 || semver.Compare(host, max) >= 0 {
		return "incompatible"
	}
	return ""
}

func (s *PluginService) scan(id string, readEntry bool) (PluginReport, []byte) {
	row := PluginReport{Plugin: Plugin{PluginManifest: PluginManifest{ID: id, Name: id, Resources: []string{}, Permissions: []string{}}}, Problem: "invalid_manifest"}
	if !pluginID.MatchString(id) {
		return row, nil
	}
	path := filepath.Join(s.Root, id)
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return row, nil
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return row, nil
	}
	defer dir.Close()
	raw, err := pluginFile(dir, "plugin.json", pluginJSONLimit)
	if err != nil {
		return row, nil
	}
	var manifest PluginManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' || dec.Decode(&manifest) != nil || dec.Decode(new(any)) != io.EOF {
		return row, nil
	}
	problem := manifestProblem(&manifest, id, s.Resources, s.Version)
	if problem == "invalid_manifest" {
		return row, nil
	}
	row.PluginManifest = manifest
	row.Legacy = manifest.Version == ""
	row.Problem = problem
	if problem != "" {
		return row, nil
	}
	if manifest.Enabled != nil && !*manifest.Enabled {
		row.Problem = "manifest_disabled"
		return row, nil
	}
	var html []byte
	if readEntry {
		html, err = pluginFile(dir, manifest.Entry, pluginHTMLLimit)
		if err != nil || strings.TrimSpace(string(html)) == "" {
			row.Problem = "entry_unavailable"
			return row, nil
		}
	}
	h := sha256.New()
	h.Write(raw)
	h.Write([]byte{0})
	h.Write(html)
	row.Digest = hex.EncodeToString(h.Sum(nil))
	row.Active = true
	return row, html
}

func (s *PluginService) ids() ([]string, error) {
	dirs, err := os.ReadDir(s.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if dir.IsDir() && pluginID.MatchString(dir.Name()) {
			ids = append(ids, dir.Name())
		}
	}
	return ids, nil // os.ReadDir returns a stable lexical order.
}

// LoadPlugins preserves the manifest-only helper for package inspection.
// Runtime requests always go through PluginService, which checks the entry
// file, the user's role and the persisted enabled state.
func LoadPlugins(root string) []PluginManifest {
	if root == "" {
		root = "plugins"
	}
	s := PluginService{Root: root, Version: cilikube.Version()}
	ids, _ := s.ids()
	var out []PluginManifest
	for _, id := range ids {
		if report, _ := s.scan(id, false); report.Active {
			out = append(out, report.PluginManifest)
		}
	}
	return out
}
