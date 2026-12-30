package web

import (
	"bytes"
	"html/template"
	"io/fs"
	"os"
	"strings"
	"testing"
)

const (
	assetCSSPath          = "assets/css/app.css"
	assetFaviconPath      = "assets/favicon.svg"
	iconsPartialPath      = "templates/partials/icons.html"
	fontSignature         = "wOF2"
	licenseMarker         = "SIL OPEN FONT LICENSE"
	interLicenseMarker    = "Inter Project Authors"
	montserratCopyright   = "Montserrat"
	layerOrderStatement   = "@layer reset, base, layout, components, utilities;"
	hoverMedia            = "@media (hover: hover) and (pointer: fine)"
	reducedMotionMedia    = "@media (prefers-reduced-motion: reduce)"
	breakpointMedia       = "@media (min-width: 768px)"
	focusOutlineSnippet   = "outline: 2px solid var(--color-accent)"
	iconViewBox           = `viewBox="0 0 24 24"`
	iconCommonAttrs       = `fill="none"`
	iconStrokeAttr        = `stroke="currentColor"`
	iconStrokeWidthAttr   = `stroke-width="2"`
	iconLineCapAttr       = `stroke-linecap="round"`
	iconLineJoinAttr      = `stroke-linejoin="round"`
	iconHiddenAttr        = `aria-hidden="true"`
	iconFocusableAttr     = `focusable="false"`
	illustrationClass     = "illustration-underwear"
	illustrationHiddenKey = `aria-hidden="true"`
)

func TestWebAssetsEmbedded(t *testing.T) {
	t.Parallel()

	required := []string{
		assetCSSPath,
		assetFaviconPath,
		"assets/fonts/Inter-cyrillic.woff2",
		"assets/fonts/Inter-latin.woff2",
		"assets/fonts/Montserrat-cyrillic.woff2",
		"assets/fonts/Montserrat-latin.woff2",
		"assets/fonts/OFL-Inter.txt",
		"assets/fonts/OFL-Montserrat.txt",
	}

	for _, name := range required {
		info, err := fs.Stat(assetsFS, name)
		if err != nil {
			t.Errorf("embedded asset %q: %v", name, err)
			continue
		}
		if info.IsDir() || info.Size() == 0 {
			t.Errorf("embedded asset %q is empty or a directory", name)
		}
	}
}

func TestWebCSSDesignSystem(t *testing.T) {
	t.Parallel()

	data, err := assetsFS.ReadFile(assetCSSPath)
	if err != nil {
		t.Fatalf("read %s: %v", assetCSSPath, err)
	}
	css := string(data)

	requiredSnippets := []string{
		layerOrderStatement,
		"--color-bg: #0F0F11;",
		"--color-surface: #141318;",
		"--color-field: #1D1C21;",
		"--color-accent: #7C8BFE;",
		"--color-text: #F2F2F4;",
		"--color-muted: #88888A;",
		"--color-border: #48474D;",
		"--color-error: #D1595B;",
		`--font-display:`,
		`--font-body:`,
		`--radius-md:`,
		`--radius-lg:`,
		`--tap-target:`,
		`--control-height:`,
		"@font-face",
		`font-family: "Inter"`,
		`font-family: "Montserrat"`,
		"font-display: swap",
		"Inter-cyrillic.woff2",
		"Inter-latin.woff2",
		"Montserrat-cyrillic.woff2",
		"Montserrat-latin.woff2",
		".btn",
		".btn:active",
		".btn:disabled",
		`[aria-busy="true"]`,
		".field",
		".field__label",
		".field__control",
		".field__error",
		".field__action",
		`[aria-invalid="true"]`,
		".card",
		".link",
		".banner-error",
		".spinner",
		".skeleton",
		".visually-hidden",
		".skip-link",
		":focus-visible",
		focusOutlineSnippet,
		hoverMedia,
		":active",
		reducedMotionMedia,
		breakpointMedia,
		"min-height: 100dvh",
		"clamp(",
	}

	for _, snippet := range requiredSnippets {
		if !strings.Contains(css, snippet) {
			t.Errorf("CSS does not contain %q", snippet)
		}
	}

	forbiddenSnippets := []string{
		"outline: none",
		"outline: 0",
		"@import",
		"http://",
		"https://",
	}

	for _, snippet := range forbiddenSnippets {
		if strings.Contains(css, snippet) {
			t.Errorf("CSS must not contain %q", snippet)
		}
	}

}

func TestWebFontsAndLicenses(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"assets/fonts/Inter-cyrillic.woff2",
		"assets/fonts/Inter-latin.woff2",
		"assets/fonts/Montserrat-cyrillic.woff2",
		"assets/fonts/Montserrat-latin.woff2",
	} {
		data, err := assetsFS.ReadFile(name)
		if err != nil {
			t.Errorf("read font %q: %v", name, err)
			continue
		}
		if !strings.HasPrefix(string(data), fontSignature) {
			t.Errorf("font %q does not start with %q", name, fontSignature)
		}
	}

	licenses := map[string][]string{
		"assets/fonts/OFL-Inter.txt":      {licenseMarker, interLicenseMarker},
		"assets/fonts/OFL-Montserrat.txt": {licenseMarker, montserratCopyright},
	}
	for name, markers := range licenses {
		data, err := assetsFS.ReadFile(name)
		if err != nil {
			t.Errorf("read license %q: %v", name, err)
			continue
		}
		text := string(data)
		for _, marker := range markers {
			if !strings.Contains(text, marker) {
				t.Errorf("license %q does not contain %q", name, marker)
			}
		}
	}
}

func TestWebFaviconSVG(t *testing.T) {
	t.Parallel()

	data, err := assetsFS.ReadFile(assetFaviconPath)
	if err != nil {
		t.Fatalf("read %s: %v", assetFaviconPath, err)
	}
	svg := strings.TrimSpace(string(data))

	if !strings.HasPrefix(svg, "<svg") {
		t.Fatalf("favicon does not start with <svg: %q", firstLine(svg))
	}
	if !strings.Contains(svg, `viewBox="0 0 24 24"`) {
		t.Error("favicon has no 24x24 viewBox")
	}

	for _, forbidden := range []string{"<script", "<image", "xlink:href", "href=\"http"} {
		if strings.Contains(svg, forbidden) {
			t.Errorf("favicon must not contain %q", forbidden)
		}
	}
}

func TestWebSVGPartials(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(iconsPartialPath)
	if err != nil {
		t.Fatalf("read %s: %v", iconsPartialPath, err)
	}

	parsed, err := template.New("icons").Parse(string(data))
	if err != nil {
		t.Fatalf("parse %s: %v", iconsPartialPath, err)
	}

	icons := []string{
		"icon-eye",
		"icon-eye-off",
		"icon-copy",
		"icon-check",
		"icon-logout",
	}

	for _, name := range icons {
		var out bytes.Buffer
		if err := parsed.ExecuteTemplate(&out, name, nil); err != nil {
			t.Errorf("execute %q: %v", name, err)
			continue
		}
		markup := out.String()

		for _, attr := range []string{
			iconViewBox,
			iconCommonAttrs,
			iconStrokeAttr,
			iconStrokeWidthAttr,
			iconLineCapAttr,
			iconLineJoinAttr,
			iconHiddenAttr,
			iconFocusableAttr,
		} {
			if !strings.Contains(markup, attr) {
				t.Errorf("%s missing attribute %s: %s", name, attr, markup)
			}
		}
		assertNoForbiddenSVGMarkup(t, name, markup)
	}

	var out bytes.Buffer
	if err := parsed.ExecuteTemplate(&out, "illustration-underwear", nil); err != nil {
		t.Fatalf("execute illustration-underwear: %v", err)
	}
	markup := out.String()

	if !strings.Contains(markup, "<svg") {
		t.Fatalf("illustration is not an SVG: %s", markup)
	}
	if !strings.Contains(markup, illustrationHiddenKey) {
		t.Errorf("illustration is not aria-hidden: %s", markup)
	}
	if !strings.Contains(markup, iconFocusableAttr) {
		t.Errorf("illustration is not focusable=false: %s", markup)
	}
	if !strings.Contains(markup, `viewBox=`) {
		t.Errorf("illustration has no viewBox: %s", markup)
	}
	if !strings.Contains(markup, illustrationClass) {
		t.Errorf("illustration has no class %q: %s", illustrationClass, markup)
	}
	assertNoForbiddenSVGMarkup(t, "illustration-underwear", markup)
}

func assertNoForbiddenSVGMarkup(t *testing.T, name, markup string) {
	t.Helper()

	for _, forbidden := range []string{"style=", "<script", "<image"} {
		if strings.Contains(markup, forbidden) {
			t.Errorf("%s must not contain %q: %s", name, forbidden, markup)
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
