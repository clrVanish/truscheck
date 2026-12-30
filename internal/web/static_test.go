package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	expectedAssetCacheControl = "public, max-age=31536000, immutable"
	hexVersionLength          = 16
	assetRoot                 = "assets"
)

func TestLoadAssetManifest(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	if len(manifest.version) != hexVersionLength {
		t.Errorf("version length = %d, want %d", len(manifest.version), hexVersionLength)
	}
	for _, r := range manifest.version {
		if !strings.ContainsRune("0123456789abcdef", r) {
			t.Errorf("version %q contains non-lowercase-hex rune %q", manifest.version, r)
			break
		}
	}

	tests := map[string]string{
		"css/app.css":                "text/css; charset=utf-8",
		"fonts/Inter-cyrillic.woff2": "font/woff2",
		"favicon.svg":                "image/svg+xml",
		"fonts/OFL-Inter.txt":        "text/plain; charset=utf-8",
	}
	for name, wantType := range tests {
		file, ok := manifest.files[name]
		if !ok {
			t.Errorf("manifest missing %q", name)
			continue
		}
		if len(file.content) == 0 {
			t.Errorf("manifest file %q has no content", name)
		}
		if file.contentType != wantType {
			t.Errorf("content type of %q = %q, want %q", name, file.contentType, wantType)
		}
	}

	again, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("second loadAssetManifest() error = %v", err)
	}
	if again.version != manifest.version {
		t.Errorf("version is not deterministic: %q != %q", manifest.version, again.version)
	}
}

func TestLoadAssetManifestVersionChangesWithContent(t *testing.T) {
	t.Parallel()

	first := fstest.MapFS{
		"assets/css/app.css": {Data: []byte("a")},
		"assets/favicon.svg": {Data: []byte("<svg/>")},
	}
	second := fstest.MapFS{
		"assets/css/app.css": {Data: []byte("b")},
		"assets/favicon.svg": {Data: []byte("<svg/>")},
	}

	firstManifest, err := loadAssetManifest(first)
	if err != nil {
		t.Fatalf("first loadAssetManifest() error = %v", err)
	}
	secondManifest, err := loadAssetManifest(second)
	if err != nil {
		t.Fatalf("second loadAssetManifest() error = %v", err)
	}

	if firstManifest.version == secondManifest.version {
		t.Errorf("version did not change after asset content change: %q", firstManifest.version)
	}
}

func TestLoadAssetManifestMissingRootFails(t *testing.T) {
	t.Parallel()

	if _, err := loadAssetManifest(fstest.MapFS{}); err == nil {
		t.Fatal("loadAssetManifest() error = nil, want error for missing assets root")
	}
}

func TestAssetManifestURL(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	got := manifest.url("css/app.css")
	want := "/assets/" + manifest.version + "/css/app.css"
	if got != want {
		t.Errorf("url() = %q, want %q", got, want)
	}

	defer func() {
		if recover() == nil {
			t.Error("url() for unknown asset did not panic")
		}
	}()
	_ = manifest.url("css/missing.css")
}

func TestStaticHandler(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /assets/{version}/{path...}", newStaticHandler(manifest))

	tests := []struct {
		name        string
		path        string
		contentType string
	}{
		{name: "css", path: "css/app.css", contentType: "text/css; charset=utf-8"},
		{name: "font", path: "fonts/Inter-cyrillic.woff2", contentType: "font/woff2"},
		{name: "favicon", path: "favicon.svg", contentType: "image/svg+xml"},
		{name: "license", path: "fonts/OFL-Inter.txt", contentType: "text/plain; charset=utf-8"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/assets/"+manifest.version+"/"+tc.path, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.contentType {
				t.Errorf("Content-Type = %q, want %q", got, tc.contentType)
			}
			if got := rec.Header().Get("Cache-Control"); got != expectedAssetCacheControl {
				t.Errorf("Cache-Control = %q, want %q", got, expectedAssetCacheControl)
			}

			want, err := fs.ReadFile(assetsFS, assetRoot+"/"+tc.path)
			if err != nil {
				t.Fatalf("read embedded asset: %v", err)
			}
			if rec.Body.String() != string(want) {
				t.Errorf("body does not match embedded asset %q", tc.path)
			}
		})
	}
}

func TestStaticHandlerNotFound(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	handler := newStaticHandler(manifest)

	tests := []struct {
		name    string
		version string
		path    string
	}{
		{name: "wrong version", version: "0000000000000000", path: "css/app.css"},
		{name: "unknown file", version: manifest.version, path: "css/missing.css"},
		{name: "traversal", version: manifest.version, path: "../templates/partials/icons.html"},
		{name: "empty path", version: manifest.version, path: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.SetPathValue("version", tc.version)
			req.SetPathValue("path", tc.path)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404", rec.Code)
			}
		})
	}
}
