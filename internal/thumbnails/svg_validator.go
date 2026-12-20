package thumbnails

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
	xmlNamespace   = "http://www.w3.org/XML/1998/namespace"

	maxSVGDepth           = 64
	maxSVGTokens          = 20000
	maxSVGAttrsPerElement = 64
)

var xmlDeclInstRe = regexp.MustCompile(
	`^\s*version\s*=\s*(?:"1\.[01]"|'1\.[01]')` +
		`(?:\s+encoding\s*=\s*(?:"[A-Za-z0-9._-]+"|'[A-Za-z0-9._-]+'))?` +
		`(?:\s+standalone\s*=\s*(?:"(?:yes|no)"|'(?:yes|no)'))?\s*$`,
)

// allowedSVGElements is the strict allowlist of static vector graphics elements.
// Active, scripting, external-resource, SMIL animation, stylesheet, and <use>
// elements are intentionally excluded.
var allowedSVGElements = map[string]bool{
	// Containers and structure
	"svg":      true,
	"g":        true,
	"defs":     true,
	"symbol":   true,
	"title":    true,
	"desc":     true,
	"clipPath": true,
	"mask":     true,
	"pattern":  true,
	"marker":   true,

	// Basic shapes
	"path":     true,
	"rect":     true,
	"circle":   true,
	"ellipse":  true,
	"line":     true,
	"polyline": true,
	"polygon":  true,

	// Static text
	"text":  true,
	"tspan": true,

	// Gradients and safe filters without external references
	"linearGradient":    true,
	"radialGradient":    true,
	"stop":              true,
	"filter":            true,
	"feGaussianBlur":    true,
	"feOffset":          true,
	"feBlend":           true,
	"feColorMatrix":     true,
	"feComposite":       true,
	"feDropShadow":      true,
	"feFlood":           true,
	"feMerge":           true,
	"feMergeNode":       true,
	"feMorphology":      true,
	"feTurbulence":      true,
	"feDisplacementMap": true,
}

// localHrefAllowedElements lists allowlisted elements that may carry a strictly
// local fragment reference (#id) via href or xlink:href.
var localHrefAllowedElements = map[string]bool{
	"linearGradient": true,
	"radialGradient": true,
	"pattern":        true,
}

// allowedNamespaceDecls restricts xmlns:* declarations to standard SVG/XML URIs.
var allowedNamespaceDecls = map[string]bool{
	svgNamespace:   true,
	xlinkNamespace: true,
	xmlNamespace:   true,
}

// urlBearingSVGAttrs lists presentation attributes that may legitimately contain
// a local url(#id) paint/filter/clip reference.
var urlBearingSVGAttrs = map[string]bool{
	"fill":         true,
	"stroke":       true,
	"clip-path":    true,
	"mask":         true,
	"filter":       true,
	"marker":       true,
	"marker-start": true,
	"marker-mid":   true,
	"marker-end":   true,
}

// allowedSVGAttrs is the strict allowlist of unprefixed SVG attributes
// (excluding xmlns, href, and style, which have dedicated validators).
var allowedSVGAttrs = map[string]bool{
	// Core / identification / accessibility
	"id":               true,
	"class":            true,
	"lang":             true,
	"role":             true,
	"aria-label":       true,
	"aria-labelledby":  true,
	"aria-describedby": true,
	"aria-hidden":      true,
	"version":          true,
	"baseProfile":      true,

	// Viewport, geometry, coordinates, gradients, patterns, markers, filters
	"viewBox":             true,
	"preserveAspectRatio": true,
	"x":                   true,
	"y":                   true,
	"width":               true,
	"height":              true,
	"x1":                  true,
	"y1":                  true,
	"x2":                  true,
	"y2":                  true,
	"cx":                  true,
	"cy":                  true,
	"r":                   true,
	"rx":                  true,
	"ry":                  true,
	"fx":                  true,
	"fy":                  true,
	"fr":                  true,
	"dx":                  true,
	"dy":                  true,
	"d":                   true,
	"points":              true,
	"pathLength":          true,
	"refX":                true,
	"refY":                true,
	"markerWidth":         true,
	"markerHeight":        true,
	"markerUnits":         true,
	"orient":              true,
	"gradientUnits":       true,
	"gradientTransform":   true,
	"spreadMethod":        true,
	"offset":              true,
	"patternUnits":        true,
	"patternContentUnits": true,
	"patternTransform":    true,
	"clipPathUnits":       true,
	"maskUnits":           true,
	"maskContentUnits":    true,
	"filterUnits":         true,
	"primitiveUnits":      true,

	// Transforms
	"transform":        true,
	"transform-origin": true,

	// Paint and presentation
	"fill":                        true,
	"fill-opacity":                true,
	"fill-rule":                   true,
	"stroke":                      true,
	"stroke-width":                true,
	"stroke-linecap":              true,
	"stroke-linejoin":             true,
	"stroke-miterlimit":           true,
	"stroke-dasharray":            true,
	"stroke-dashoffset":           true,
	"stroke-opacity":              true,
	"opacity":                     true,
	"color":                       true,
	"stop-color":                  true,
	"stop-opacity":                true,
	"flood-color":                 true,
	"flood-opacity":               true,
	"lighting-color":              true,
	"display":                     true,
	"visibility":                  true,
	"overflow":                    true,
	"isolation":                   true,
	"mix-blend-mode":              true,
	"clip-path":                   true,
	"clip-rule":                   true,
	"mask":                        true,
	"filter":                      true,
	"marker":                      true,
	"marker-start":                true,
	"marker-mid":                  true,
	"marker-end":                  true,
	"color-interpolation":         true,
	"color-interpolation-filters": true,
	"color-rendering":             true,
	"shape-rendering":             true,
	"image-rendering":             true,
	"text-rendering":              true,
	"vector-effect":               true,
	"paint-order":                 true,
	"direction":                   true,
	"unicode-bidi":                true,
	"writing-mode":                true,

	// Text presentation
	"font-family":        true,
	"font-size":          true,
	"font-style":         true,
	"font-variant":       true,
	"font-weight":        true,
	"font-stretch":       true,
	"letter-spacing":     true,
	"word-spacing":       true,
	"text-anchor":        true,
	"text-decoration":    true,
	"dominant-baseline":  true,
	"alignment-baseline": true,
	"baseline-shift":     true,
	"lengthAdjust":       true,
	"textLength":         true,
	"rotate":             true,

	// Safe filter primitive attributes
	"in":               true,
	"in2":              true,
	"result":           true,
	"stdDeviation":     true,
	"edgeMode":         true,
	"mode":             true,
	"type":             true,
	"values":           true,
	"operator":         true,
	"k1":               true,
	"k2":               true,
	"k3":               true,
	"k4":               true,
	"radius":           true,
	"baseFrequency":    true,
	"numOctaves":       true,
	"seed":             true,
	"stitchTiles":      true,
	"scale":            true,
	"xChannelSelector": true,
	"yChannelSelector": true,
}

// allowedSVGStyleProps is the strict allowlist of CSS properties accepted in inline style="...".
var allowedSVGStyleProps = map[string]bool{
	"fill":                        true,
	"fill-opacity":                true,
	"fill-rule":                   true,
	"stroke":                      true,
	"stroke-width":                true,
	"stroke-linecap":              true,
	"stroke-linejoin":             true,
	"stroke-miterlimit":           true,
	"stroke-dasharray":            true,
	"stroke-dashoffset":           true,
	"stroke-opacity":              true,
	"opacity":                     true,
	"color":                       true,
	"background-color":            true,
	"stop-color":                  true,
	"stop-opacity":                true,
	"flood-color":                 true,
	"flood-opacity":               true,
	"lighting-color":              true,
	"display":                     true,
	"visibility":                  true,
	"overflow":                    true,
	"isolation":                   true,
	"mix-blend-mode":              true,
	"clip-path":                   true,
	"clip-rule":                   true,
	"mask":                        true,
	"filter":                      true,
	"marker":                      true,
	"marker-start":                true,
	"marker-mid":                  true,
	"marker-end":                  true,
	"color-interpolation":         true,
	"color-interpolation-filters": true,
	"color-rendering":             true,
	"shape-rendering":             true,
	"image-rendering":             true,
	"text-rendering":              true,
	"vector-effect":               true,
	"paint-order":                 true,
	"direction":                   true,
	"unicode-bidi":                true,
	"writing-mode":                true,
	"transform":                   true,
	"transform-origin":            true,
	"font":                        true,
	"font-family":                 true,
	"font-size":                   true,
	"font-style":                  true,
	"font-variant":                true,
	"font-weight":                 true,
	"font-stretch":                true,
	"letter-spacing":              true,
	"word-spacing":                true,
	"text-anchor":                 true,
	"text-decoration":             true,
	"dominant-baseline":           true,
	"alignment-baseline":          true,
	"baseline-shift":              true,
	"enable-background":           true,
}

// isStaticSafeSVG strictly validates s as a well-formed, static, allowlisted SVG XML document.
func isStaticSafeSVG(s string) bool {
	if len(s) == 0 || len(s) > maxSafeSVGBytes || !utf8.ValidString(s) {
		return false
	}
	if strings.IndexByte(s, 0) != -1 {
		return false
	}
	// Strip a single optional UTF-8 BOM before strict XML decoding.
	s = strings.TrimPrefix(s, "\xef\xbb\xbf")

	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = true
	dec.Entity = nil

	var (
		tokens      int
		depth       int
		seenXMLDecl bool
		seenRoot    bool
		rootClosed  bool
	)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		tokens++
		if tokens > maxSVGTokens {
			return false
		}

		switch t := tok.(type) {
		case xml.Directive:
			// Reject all directives: <!DOCTYPE ...>, <!ENTITY ...>, etc.
			return false

		case xml.ProcInst:
			// Allow at most one standard <?xml ...?> declaration before the root element.
			if seenRoot || seenXMLDecl || t.Target != "xml" {
				return false
			}
			if !xmlDeclInstRe.Match(t.Inst) {
				return false
			}
			seenXMLDecl = true

		case xml.Comment:
			// XML 1.0 forbids "--" inside comments.
			if bytes.Contains(t, []byte("--")) {
				return false
			}

		case xml.CharData:
			if !seenRoot || rootClosed {
				if len(bytes.TrimSpace(t)) != 0 {
					return false
				}
			}

		case xml.StartElement:
			if rootClosed {
				return false
			}
			depth++
			if depth > maxSVGDepth {
				return false
			}
			if t.Name.Space != "" && t.Name.Space != svgNamespace {
				return false
			}
			if !seenRoot {
				if t.Name.Local != "svg" {
					return false
				}
				seenRoot = true
			}
			if !allowedSVGElements[t.Name.Local] {
				return false
			}
			if !validateSVGAttributes(t.Name.Local, t.Attr) {
				return false
			}

		case xml.EndElement:
			depth--
			if depth < 0 {
				return false
			}
			if depth == 0 {
				rootClosed = true
			}

		default:
			return false
		}
	}

	return seenRoot && rootClosed && depth == 0
}

func validateSVGAttributes(elemLocal string, attrs []xml.Attr) bool {
	if len(attrs) > maxSVGAttrsPerElement {
		return false
	}

	type attrKey struct {
		space string
		local string
	}
	seen := make(map[attrKey]struct{}, len(attrs))

	for _, attr := range attrs {
		key := attrKey{space: attr.Name.Space, local: attr.Name.Local}
		if _, dup := seen[key]; dup {
			return false
		}
		seen[key] = struct{}{}

		if hasDisallowedControlChars(attr.Value) {
			return false
		}

		localLower := strings.ToLower(attr.Name.Local)

		// Defense-in-depth: reject any event handler attribute regardless of namespace or casing.
		if strings.HasPrefix(localLower, "on") {
			return false
		}

		switch attr.Name.Space {
		case "":
			if !validateUnprefixedSVGAttr(elemLocal, attr.Name.Local, localLower, attr.Value) {
				return false
			}

		case "xmlns":
			if !allowedNamespaceDecls[attr.Value] {
				return false
			}

		case "xml", xmlNamespace:
			if !validateXMLNamespaceAttr(attr.Name.Local, attr.Value) {
				return false
			}

		case xlinkNamespace:
			if attr.Name.Local != "href" || !localHrefAllowedElements[elemLocal] {
				return false
			}
			if !isValidLocalFragmentRef(strings.TrimSpace(attr.Value)) {
				return false
			}

		default:
			return false
		}
	}

	return true
}

func validateUnprefixedSVGAttr(elemLocal, local, localLower, val string) bool {
	switch localLower {
	case "xmlns":
		if local != "xmlns" {
			return false
		}
		return val == "" || val == svgNamespace

	case "href":
		if local != "href" || !localHrefAllowedElements[elemLocal] {
			return false
		}
		return isValidLocalFragmentRef(strings.TrimSpace(val))

	case "src", "action", "formaction", "data":
		return false

	case "style":
		if local != "style" {
			return false
		}
		return validateStyleAttr(val)
	}

	if !allowedSVGAttrs[local] {
		return false
	}

	if urlBearingSVGAttrs[local] {
		return validatePresentationValue(val, true)
	}

	if local == "id" {
		return isValidSVGElementID(val)
	}

	return validatePresentationValue(val, false)
}

func validateXMLNamespaceAttr(local, val string) bool {
	switch local {
	case "space":
		return val == "default" || val == "preserve"
	case "lang":
		return isValidLangTag(val)
	case "id":
		return isValidSVGElementID(val)
	default:
		return false
	}
}

func validateStyleAttr(val string) bool {
	if strings.TrimSpace(val) == "" {
		return true
	}
	// Reject CSS escapes, comments, and at-rules (@import, @font-face, etc.) outright.
	if strings.ContainsAny(val, `\@`) || strings.Contains(val, "/*") || strings.Contains(val, "*/") {
		return false
	}
	if containsDangerousCSSToken(val) {
		return false
	}

	declarations := strings.Split(val, ";")
	for _, decl := range declarations {
		decl = strings.TrimSpace(decl)
		if decl == "" {
			continue
		}
		colon := strings.IndexByte(decl, ':')
		if colon <= 0 {
			return false
		}
		prop := strings.ToLower(strings.TrimSpace(decl[:colon]))
		propVal := strings.TrimSpace(decl[colon+1:])
		if prop == "" || propVal == "" {
			return false
		}
		if !allowedSVGStyleProps[prop] {
			return false
		}
		if !validatePresentationValue(propVal, urlBearingSVGAttrs[prop]) {
			return false
		}
	}

	return true
}

func validatePresentationValue(val string, allowLocalURL bool) bool {
	if strings.ContainsAny(val, `\@`) || strings.Contains(val, "/*") || strings.Contains(val, "*/") {
		return false
	}
	if containsDangerousCSSToken(val) {
		return false
	}
	if !allowLocalURL {
		return !containsURLCall(val)
	}
	return validateLocalURLsOnly(val)
}

func containsDangerousCSSToken(val string) bool {
	compact := compactLowerASCII(val)
	forbidden := []string{
		"@import",
		"expression(",
		"javascript:",
		"vbscript:",
		"behavior:",
		"-moz-binding",
		"data:",
		"http:",
		"https:",
		"//",
		"image-set(",
		"cross-fade(",
		"image(",
		"src(",
	}
	for _, tok := range forbidden {
		if strings.Contains(compact, tok) {
			return true
		}
	}
	return false
}

func containsURLCall(val string) bool {
	lower := strings.ToLower(val)
	i := 0
	for i < len(lower) {
		idx := strings.Index(lower[i:], "url")
		if idx == -1 {
			return false
		}
		pos := i + idx
		if pos > 0 && isCSSIdentChar(lower[pos-1]) {
			i = pos + 3
			continue
		}
		j := pos + 3
		for j < len(lower) && isASCIIWhitespace(lower[j]) {
			j++
		}
		if j < len(lower) && lower[j] == '(' {
			return true
		}
		i = pos + 3
	}
	return false
}

// validateLocalURLsOnly ensures every url(...) call in val references strictly
// a local fragment identifier matching ^#[A-Za-z_][A-Za-z0-9_.-]*$.
func validateLocalURLsOnly(val string) bool {
	lower := strings.ToLower(val)
	i := 0
	for i < len(lower) {
		idx := strings.Index(lower[i:], "url")
		if idx == -1 {
			return true
		}
		pos := i + idx
		if pos > 0 && isCSSIdentChar(lower[pos-1]) {
			i = pos + 3
			continue
		}
		j := pos + 3
		for j < len(lower) && isASCIIWhitespace(lower[j]) {
			j++
		}
		if j >= len(lower) || lower[j] != '(' {
			i = pos + 3
			continue
		}

		closeIdx := strings.IndexByte(val[j+1:], ')')
		if closeIdx == -1 {
			return false
		}
		inner := strings.TrimSpace(val[j+1 : j+1+closeIdx])
		if len(inner) >= 2 &&
			((inner[0] == '"' && inner[len(inner)-1] == '"') ||
				(inner[0] == '\'' && inner[len(inner)-1] == '\'')) {
			inner = strings.TrimSpace(inner[1 : len(inner)-1])
		}
		if !isValidLocalFragmentRef(inner) {
			return false
		}
		i = j + 1 + closeIdx + 1
	}
	return true
}

// isValidLocalFragmentRef checks s matches ^#[A-Za-z_][A-Za-z0-9_.-]*$.
func isValidLocalFragmentRef(s string) bool {
	if len(s) < 2 || s[0] != '#' {
		return false
	}
	first := s[1]
	if !((first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z') || first == '_') {
		return false
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func isValidSVGElementID(s string) bool {
	if len(s) == 0 || len(s) > 256 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-' || c == ':') {
			return false
		}
	}
	return true
}

func isValidLangTag(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func hasDisallowedControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x7f || (c < 0x20 && c != '\t' && c != '\n' && c != '\r') {
			return true
		}
	}
	return false
}

func compactLowerASCII(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isASCIIWhitespace(c) {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isASCIIWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isCSSIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
}
