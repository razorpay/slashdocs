package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/png" // registers the PNG decoder for image.DecodeConfig
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

// DefaultProductName is the product name a deployment shows without a brand.
const DefaultProductName = "slashdocs"

// maxBrandSVGBytes bounds a brand logo or favicon. A wordmark or icon is a few
// kilobytes; the limit only stops an operator from shipping a raster in an SVG.
const maxBrandSVGBytes = 256 << 10

// maxBrandLinkPreviewBytes bounds the link preview image. Slack, Teams and
// others fetch it for every link; a 1200×630 card is usually under 300 KiB.
const maxBrandLinkPreviewBytes = 2 << 20

// The link preview image is a 1200×630 PNG, the size og:image:width and
// og:image:height announce.
const (
	linkPreviewWidth  = 1200
	linkPreviewHeight = 630
)

// DefaultProductDescription describes the product in the head of every page
// that is not a document.
const DefaultProductDescription = "The collaborative workspace for agentic organizations."

var brandAccentPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// BrandSettings is the raw operator configuration for a deployment's brand.
// Every field is optional; an empty BrandSettings keeps the slashdocs look.
type BrandSettings struct {
	// Name replaces "slashdocs" as the product name in the page title, link
	// previews, the MCP server name and the MCP install buttons.
	Name string
	// Logo is an SVG that replaces the header wordmark. LogoDark is the same
	// logo for the dark theme; without it, Logo is used in both themes.
	Logo, LogoDark []byte
	// Favicon is an SVG for the browser tab. Without it, Logo is used.
	Favicon []byte
	// AccentColor is a #rrggbb color for buttons, links and focus rings.
	AccentColor string
	// Description replaces the slashdocs tagline in the head, and so the link
	// preview, of every page that is not a document.
	Description string
	// LinkPreview is a 1200×630 PNG that replaces the slashdocs card in link
	// previews of every page.
	LinkPreview []byte
	// Gradient is two #rrggbb colors, comma-separated ("#003542,#006a8b"): the
	// deep and the bright stop of the hero gradient behind the top of each page,
	// and of the glow on the composer ring and selected rows.
	Gradient string
}

// Brand is a validated BrandSettings, ready to serve.
type Brand struct {
	name        string
	description string
	accentColor string
	gradient    []string // [deep, bright], or nil for the slashdocs blues
	assets      map[string]brandAsset
}

type brandAsset struct {
	body        []byte
	version     string
	contentType string
}

const (
	brandLogoPath        = "logo.svg"
	brandLogoDarkPath    = "logo-dark.svg"
	brandFaviconPath     = "favicon.svg"
	brandLinkPreviewPath = "link-preview.png"
)

// ParseBrand validates settings. Each SVG must be a well-formed SVG document
// without a DOCTYPE and at most 256 KiB, and the link preview a 1200×630 PNG of
// at most 2 MiB, so a misconfigured file stops the server at boot rather than
// showing a broken header or card.
func ParseBrand(settings BrandSettings) (Brand, error) {
	b := Brand{
		name:        strings.TrimSpace(settings.Name),
		description: strings.TrimSpace(settings.Description),
	}
	if strings.ContainsAny(b.name, "\r\n") || len(b.name) > 80 {
		return Brand{}, errors.New("brand name must be one line of at most 80 bytes")
	}
	if strings.ContainsAny(b.description, "\r\n") || len(b.description) > 300 {
		return Brand{}, errors.New("brand description must be one line of at most 300 bytes")
	}
	if settings.AccentColor != "" {
		if !brandAccentPattern.MatchString(settings.AccentColor) {
			return Brand{}, fmt.Errorf("brand accent color must look like #rrggbb (got %q)", settings.AccentColor)
		}
		b.accentColor = strings.ToLower(settings.AccentColor)
	}
	if settings.Gradient != "" {
		stops := strings.Split(settings.Gradient, ",")
		for i := range stops {
			stops[i] = strings.ToLower(strings.TrimSpace(stops[i]))
		}
		if len(stops) != 2 || !brandAccentPattern.MatchString(stops[0]) || !brandAccentPattern.MatchString(stops[1]) {
			return Brand{}, fmt.Errorf("brand gradient must be two colors like #003542,#006a8b (got %q)", settings.Gradient)
		}
		b.gradient = stops
	}
	assets, err := parseBrandAssets(settings)
	if err != nil {
		return Brand{}, err
	}
	b.assets = assets
	return b, nil
}

// parseBrandAssets validates the brand files and returns them by their path
// under /brand/.
func parseBrandAssets(settings BrandSettings) (map[string]brandAsset, error) {
	assets := map[string]brandAsset{}
	for _, file := range []struct {
		path, label string
		body        []byte
	}{
		{brandLogoPath, "logo", settings.Logo},
		{brandLogoDarkPath, "dark logo", settings.LogoDark},
		{brandFaviconPath, "favicon", settings.Favicon},
	} {
		if file.body == nil {
			continue
		}
		if err := validateBrandSVG(file.body); err != nil {
			return nil, fmt.Errorf("brand %s: %w", file.label, err)
		}
		assets[file.path] = newBrandAsset(file.body, "image/svg+xml")
	}
	if settings.LinkPreview != nil {
		if err := validateLinkPreview(settings.LinkPreview); err != nil {
			return nil, fmt.Errorf("brand link preview: %w", err)
		}
		assets[brandLinkPreviewPath] = newBrandAsset(settings.LinkPreview, "image/png")
	}
	if _, ok := assets[brandLogoDarkPath]; ok {
		if _, ok := assets[brandLogoPath]; !ok {
			return nil, errors.New("brand dark logo needs a logo")
		}
	}
	return assets, nil
}

func newBrandAsset(body []byte, contentType string) brandAsset {
	sum := sha256.Sum256(body)
	return brandAsset{body: body, version: hex.EncodeToString(sum[:6]), contentType: contentType}
}

func validateLinkPreview(body []byte) error {
	if len(body) > maxBrandLinkPreviewBytes {
		return fmt.Errorf("file is %d bytes, more than %d", len(body), maxBrandLinkPreviewBytes)
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || format != "png" {
		return errors.New("file is not a PNG image")
	}
	if config.Width != linkPreviewWidth || config.Height != linkPreviewHeight {
		return fmt.Errorf("image is %d×%d, want %d×%d", config.Width, config.Height, linkPreviewWidth, linkPreviewHeight)
	}
	return nil
}

func validateBrandSVG(body []byte) error {
	if len(body) == 0 {
		return errors.New("file is empty")
	}
	if len(body) > maxBrandSVGBytes {
		return fmt.Errorf("file is %d bytes, more than %d", len(body), maxBrandSVGBytes)
	}
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return errors.New("file has no <svg> element")
		}
		if err != nil {
			return fmt.Errorf("file is not well-formed XML: %w", err)
		}
		switch t := token.(type) {
		case xml.Directive:
			return errors.New("file must not contain a DOCTYPE or other directive")
		case xml.StartElement:
			if t.Name.Local != "svg" {
				return fmt.Errorf("root element is <%s>, want <svg>", t.Name.Local)
			}
			return nil
		}
	}
}

// ProductName is the brand name, or "slashdocs" without one.
func (b Brand) ProductName() string {
	if b.name == "" {
		return DefaultProductName
	}
	return b.name
}

// ProductDescription is the brand description, or the slashdocs tagline
// without one.
func (b Brand) ProductDescription() string {
	if b.description == "" {
		return DefaultProductDescription
	}
	return b.description
}

// linkPreviewURL is the path of the brand's link preview image, or "" to keep
// the slashdocs card.
func (b Brand) linkPreviewURL() string {
	return b.assetURL(brandLinkPreviewPath)
}

// isBranded reports whether any brand setting differs from the slashdocs look.
func (b Brand) isBranded() bool {
	return b.name != "" || b.description != "" || b.accentColor != "" || b.gradient != nil || len(b.assets) > 0
}

func (b Brand) assetURL(path string) string {
	asset, ok := b.assets[path]
	if !ok {
		return ""
	}
	return "/brand/" + path + "?v=" + asset.version
}

// shellFragment is injected before </head> of the web app shell. It carries
// the brand to the frontend and sets the accent color before the first paint.
func (b Brand) shellFragment() []byte {
	var out bytes.Buffer
	config := map[string]any{"name": b.ProductName()}
	if logo := b.assetURL(brandLogoPath); logo != "" {
		config["logo"] = logo
	}
	if logoDark := b.assetURL(brandLogoDarkPath); logoDark != "" {
		config["logoDark"] = logoDark
	}
	if b.gradient != nil {
		config["gradient"] = b.gradient
	}
	// json.Marshal escapes <, > and &, so the value cannot close the script.
	encoded, err := json.Marshal(config)
	if err != nil {
		panic(err) // unreachable: strings and string slices always encode
	}
	out.WriteString("<script>window.__SLASHDOCS_BRAND__ = ")
	out.Write(encoded)
	out.WriteString(";</script>\n")
	if c := b.accentColor; c != "" {
		// The color is validated as #rrggbb, so it is safe in CSS. The darker and
		// muted shades follow from it, for the light and the dark theme.
		fmt.Fprintf(&out, "<style>:root{--color-accent:%[1]s;--color-accent-strong:color-mix(in oklab,%[1]s 82%%,black);"+
			"--color-accent-muted:color-mix(in oklab,%[1]s 12%%,white)}"+
			".dark{--color-accent:%[1]s;--color-accent-strong:color-mix(in oklab,%[1]s 82%%,black);"+
			"--color-accent-muted:color-mix(in oklab,%[1]s 24%%,#131415)}</style>\n", c)
	}
	if g := b.gradient; g != nil {
		// The RazorSense tokens of styles.css, from the two validated stops: the
		// ring around the composer and the wash behind a selected row. The
		// backdrop itself is drawn by the frontend from window.__SLASHDOCS_BRAND__.
		fmt.Fprintf(&out, "<style>:root{"+
			"--razorsense-border:linear-gradient(110deg,%[2]s,color-mix(in oklab,%[2]s 55%%,white),"+
			"color-mix(in oklab,%[2]s 20%%,white),color-mix(in oklab,%[2]s 55%%,white),%[2]s);"+
			"--razorsense-wash-from:color-mix(in oklab,%[2]s 70%%,white);"+
			"--razorsense-wash-via:color-mix(in oklab,%[2]s 45%%,white);"+
			"--razorsense-wash-to:color-mix(in oklab,%[2]s 15%%,white)}"+
			".dark{"+
			"--razorsense-border:linear-gradient(110deg,%[1]s,%[2]s,color-mix(in oklab,%[2]s 60%%,white),%[2]s,%[1]s);"+
			"--razorsense-wash-from:color-mix(in oklab,%[2]s 70%%,transparent);"+
			"--razorsense-wash-via:color-mix(in oklab,%[2]s 40%%,transparent);"+
			"--razorsense-wash-to:transparent}</style>\n", g[0], g[1])
	}
	return out.Bytes()
}

// applyToShell puts the brand into the web app shell: the generic title, the
// favicon and the fragment before </head>. Without a brand it returns index
// unchanged.
func (b Brand) applyToShell(index []byte) []byte {
	if !b.isBranded() {
		return index
	}
	index = bytes.Replace(index, []byte(shellTitle), []byte("<title>"+html.EscapeString(b.ProductName())+"</title>"), 1)
	favicon := b.assetURL(brandFaviconPath)
	if favicon == "" {
		favicon = b.assetURL(brandLogoPath)
	}
	if favicon != "" {
		index = bytes.Replace(index, []byte(`href="/favicon.svg"`), []byte(`href="`+favicon+`"`), 1)
	}
	return bytes.Replace(index, []byte("</head>"), append(b.shellFragment(), "</head>"...), 1)
}

// serveBrandAsset serves a brand SVG or the link preview PNG. An SVG is
// untrusted markup, so the response is sandboxed: a script inside it cannot
// run, even when the file is opened directly.
func (b Brand) serveBrandAsset(c *gin.Context) {
	asset, ok := b.assets[strings.TrimPrefix(c.Param("file"), "/")]
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "public, max-age=86400")
	c.Data(http.StatusOK, asset.contentType, asset.body)
}
