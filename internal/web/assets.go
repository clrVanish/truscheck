package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// assetsFS embeds the static design-system assets served by the web layer.
//
//go:embed assets
var assetsFS embed.FS

const (
	assetDirectory  = "assets"
	assetVersionLen = 16
)

type assetManifest struct {
	version string
	files   map[string]asset
}

type asset struct {
	content     []byte
	contentType string
}

func loadAssetManifest(fsys fs.FS) (assetManifest, error) {
	manifest := assetManifest{files: make(map[string]asset)}

	err := fs.WalkDir(fsys, assetDirectory, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}

		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}

		relative := strings.TrimPrefix(strings.TrimPrefix(name, assetDirectory), "/")
		manifest.files[relative] = asset{
			content:     content,
			contentType: assetContentType(relative),
		}

		return nil
	})
	if err != nil {
		return assetManifest{}, fmt.Errorf("web: load assets: %w", err)
	}
	if len(manifest.files) == 0 {
		return assetManifest{}, fmt.Errorf("web: load assets: no files in %q", assetDirectory)
	}

	manifest.version = assetVersion(manifest.files)

	return manifest, nil
}

func assetVersion(files map[string]asset) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	hash := sha256.New()
	for _, name := range names {
		_, _ = hash.Write([]byte(name))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write(files[name].content)
		_, _ = hash.Write([]byte{0})
	}

	return hex.EncodeToString(hash.Sum(nil))[:assetVersionLen]
}

func assetContentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".svg":
		return "image/svg+xml"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func (m assetManifest) url(name string) string {
	if _, ok := m.files[name]; !ok {
		panic(fmt.Sprintf("web: unknown asset %q", name))
	}

	return "/assets/" + m.version + "/" + name
}
