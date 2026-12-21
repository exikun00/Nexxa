package thumbnails

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestIsStaticSafeSVGAllowlist(t *testing.T) {
	safeCases := []struct {
		name string
		svg  string
	}{
		{
			name: "minimal_svg_without_xmlns",
			svg:  `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`,
		},
		{
			name: "xml_declaration_and_utf8_bom",
			svg:  "\xef\xbb\xbf<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 64 64\"><rect x=\"4\" y=\"4\" width=\"56\" height=\"56\" rx=\"8\" fill=\"#4F46E5\"/></svg>",
		},
		{
			name: "shapes_groups_gradients_and_local_url",
			svg: `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 100 100" width="100" height="100">
  <!-- Safe static illustration -->
  <title>Logo</title>
  <desc>Static icon</desc>
  <defs>
    <linearGradient id="grad1" x1="0%" y1="0%" x2="100%" y2="100%">
      <stop offset="0%" style="stop-color:#4F46E5;stop-opacity:1"/>
      <stop offset="100%" stop-color="#06B6D4" stop-opacity="0.9"/>
    </linearGradient>
    <linearGradient id="grad2" xlink:href="#grad1" x1="0" y1="1" x2="1" y2="0"/>
    <clipPath id="clip_box">
      <rect x="0" y="0" width="100" height="100" rx="12"/>
    </clipPath>
    <filter id="soft_blur">
      <feGaussianBlur in="SourceGraphic" stdDeviation="2"/>
    </filter>
  </defs>
  <g clip-path="url(#clip_box)" filter="url('#soft_blur')">
    <rect x="5" y="5" width="90" height="90" fill="url(#grad1)" stroke="#1E293B" stroke-width="2"/>
    <path d="M10 80 Q 50 10 90 80 Z" style="fill: url(#grad2); opacity: 0.85;"/>
    <circle cx="50" cy="50" r="12" fill="#FFFFFF"/>
    <ellipse cx="20" cy="20" rx="6" ry="4" fill="#F59E0B"/>
    <line x1="10" y1="90" x2="90" y2="90" stroke="#0F172A"/>
    <polyline points="10,10 20,20 30,10" fill="none" stroke="#10B981"/>
    <polygon points="50,15 60,35 40,35" fill="#EC4899"/>
    <text x="50" y="95" text-anchor="middle" font-family="sans-serif" font-size="12" xml:space="preserve"><tspan>Nexxa &#169;</tspan></text>
  </g>
</svg>`,
		},
		{
			name: "filter_merge_and_drop_shadow",
			svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 120">
  <defs>
    <filter id="shadow">
      <feDropShadow dx="1" dy="2" stdDeviation="2" flood-color="#000" flood-opacity="0.25"/>
      <feMerge><feMergeNode in="SourceGraphic"/></feMerge>
    </filter>
  </defs>
  <rect x="10" y="10" width="100" height="100" fill="#fff" filter="url(#shadow)"/>
</svg>`,
		},
		{
			name: "marker_local_url",
			svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
  <defs>
    <marker id="arrow-1" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="6" markerHeight="6" orient="auto">
      <path d="M 0 0 L 10 5 L 0 10 z" fill="#000"/>
    </marker>
  </defs>
  <line x1="10" y1="50" x2="90" y2="50" stroke="#000" marker-end="url(#arrow-1)"/>
</svg>`,
		},
		{
			name: "generated_text_preview_svg",
			svg:  string(renderTextPreviewSVG("notes.md", "# Title <script>alert(1)</script>\nLine & 'quotes' \"double\" > 2")),
		},
	}

	for _, tc := range safeCases {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			if !isStaticSafeSVG(tc.svg) {
				t.Errorf("expected isStaticSafeSVG to accept %s", tc.name)
			}
		})
	}
}

func TestIsStaticSafeSVGRejectsBypassVectors(t *testing.T) {
	deeplyNested := strings.Repeat("<g>", maxSVGDepth+2) + `<rect width="1" height="1"/>` + strings.Repeat("</g>", maxSVGDepth+2)
	deeplyNestedSVG := `<svg xmlns="http://www.w3.org/2000/svg">` + deeplyNested + `</svg>`

	tooManyTokens := `<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat(`<rect/>`, (maxSVGTokens/2)+5) + `</svg>`

	oversized := `<svg xmlns="http://www.w3.org/2000/svg"><desc>` + strings.Repeat("a", maxSafeSVGBytes+10) + `</desc></svg>`

	unsafeCases := []struct {
		name string
		svg  string
	}{
		// Scripting & event handlers
		{"script_tag", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
		{"script_tag_mixed_case", `<svg xmlns="http://www.w3.org/2000/svg"><ScRiPt>alert(1)</ScRiPt></svg>`},
		{"onload_lower", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect width="10" height="10"/></svg>`},
		{"onload_upper", `<svg xmlns="http://www.w3.org/2000/svg" ONLOAD="alert(1)"><rect width="10" height="10"/></svg>`},
		{"onclick_entity_encoded", `<svg xmlns="http://www.w3.org/2000/svg" onclick="&#97;lert(1)"><rect width="10" height="10"/></svg>`},
		{"onbegin_on_rect", `<svg xmlns="http://www.w3.org/2000/svg"><rect onbegin="alert(1)"/></svg>`},
		{"xml_events_namespace", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:ev="http://www.w3.org/2001/xml-events" ev:event="load"><rect/></svg>`},
		{"xml_base_attribute", `<svg xmlns="http://www.w3.org/2000/svg" xml:base="https://evil.test/"><rect/></svg>`},
		{"prefixed_svg_script", `<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:script>alert(1)</svg:script></svg:svg>`},
		{"undeclared_xlink_prefix", `<svg xmlns="http://www.w3.org/2000/svg"><defs><linearGradient xlink:href="#g1"/></defs></svg>`},
		{"malicious_xmlns_decl", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="javascript:alert(1)"><rect/></svg>`},
		{"style_image_set", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: image-set('https://evil.test/x.png' 1x)"/></svg>`},

		// Numeric / hex XML entity bypasses
		{"a_href_hex_javascript", `<svg xmlns="http://www.w3.org/2000/svg"><a href="&#x6a;avascript:alert(1)"><rect width="10" height="10"/></a></svg>`},
		{"a_href_dec_javascript", `<svg xmlns="http://www.w3.org/2000/svg"><a href="&#106;avascript:alert(1)"><rect width="10" height="10"/></a></svg>`},
		{"gradient_xlink_href_hex_javascript", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs><linearGradient xlink:href="&#x6a;avascript:alert(1)"/></defs></svg>`},
		{"gradient_href_external", `<svg xmlns="http://www.w3.org/2000/svg"><defs><linearGradient href="https://evil.test/g.svg#g1"/></defs></svg>`},
		{"gradient_href_proto_relative", `<svg xmlns="http://www.w3.org/2000/svg"><defs><linearGradient href="//evil.test/g.svg#g1"/></defs></svg>`},
		{"fill_entity_url_https", `<svg xmlns="http://www.w3.org/2000/svg"><rect fill="&#x75;rl(https://evil.test/p.svg#p1)"/></svg>`},

		// Processing instructions & DOCTYPE / XXE
		{"xml_stylesheet_pi", `<?xml-stylesheet type="text/xsl" href="https://evil.test/x.xsl"?><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},
		{"unknown_pi", `<?custom-pi data="1"?><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},
		{"xml_decl_after_root", `<svg xmlns="http://www.w3.org/2000/svg"><?xml version="1.0"?><rect/></svg>`},
		{"doctype_xxe", `<!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg xmlns="http://www.w3.org/2000/svg"><text>&xxe;</text></svg>`},
		{"doctype_simple", `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},
		{"undeclared_entity", `<svg xmlns="http://www.w3.org/2000/svg"><text>&xxe;</text></svg>`},
		{"non_utf8_declared_encoding", `<?xml version="1.0" encoding="ISO-8859-1"?><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},

		// Disallowed / dangerous elements
		{"foreign_object_xhtml", `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><body xmlns="http://www.w3.org/1999/xhtml"><script>alert(1)</script></body></foreignObject></svg>`},
		{"iframe", `<svg xmlns="http://www.w3.org/2000/svg"><iframe src="https://evil.test/"/></svg>`},
		{"object", `<svg xmlns="http://www.w3.org/2000/svg"><object data="https://evil.test/x"/></svg>`},
		{"embed", `<svg xmlns="http://www.w3.org/2000/svg"><embed src="https://evil.test/x"/></svg>`},
		{"image_external_href", `<svg xmlns="http://www.w3.org/2000/svg"><image href="https://evil.test/track.png"/></svg>`},
		{"feimage_xlink_href", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs><filter id="f"><feImage xlink:href="https://evil.test/track.png"/></filter></defs></svg>`},
		{"use_external", `<svg xmlns="http://www.w3.org/2000/svg"><use href="https://evil.test/x.svg#payload"/></svg>`},
		{"use_local_disallowed", `<svg xmlns="http://www.w3.org/2000/svg"><defs><rect id="r"/></defs><use href="#r"/></svg>`},
		{"anchor_tag", `<svg xmlns="http://www.w3.org/2000/svg"><a href="#local"><rect/></a></svg>`},
		{"set_smil", `<svg xmlns="http://www.w3.org/2000/svg"><set attributeName="onmouseover" to="alert(1)"/></svg>`},
		{"animate_smil", `<svg xmlns="http://www.w3.org/2000/svg"><animate attributeName="x" from="0" to="10" dur="1s"/></svg>`},
		{"animateTransform_smil", `<svg xmlns="http://www.w3.org/2000/svg"><animateTransform attributeName="transform" type="rotate" from="0" to="360"/></svg>`},
		{"animateMotion_smil", `<svg xmlns="http://www.w3.org/2000/svg"><animateMotion path="M0,0 L10,10"/></svg>`},
		{"handler_tag", `<svg xmlns="http://www.w3.org/2000/svg"><handler>alert(1)</handler></svg>`},
		{"listener_tag", `<svg xmlns="http://www.w3.org/2000/svg"><listener event="load" handler="#h"/></svg>`},
		{"style_tag_import", `<svg xmlns="http://www.w3.org/2000/svg"><style>@import url("https://evil.test/a.css");</style></svg>`},
		{"style_tag_plain", `<svg xmlns="http://www.w3.org/2000/svg"><style>rect { fill: red; }</style><rect/></svg>`},
		{"link_tag", `<svg xmlns="http://www.w3.org/2000/svg"><link rel="stylesheet" href="https://evil.test/a.css"/></svg>`},
		{"meta_tag", `<svg xmlns="http://www.w3.org/2000/svg"><meta http-equiv="refresh" content="0;url=https://evil.test/"/></svg>`},
		{"audio_tag", `<svg xmlns="http://www.w3.org/2000/svg"><audio src="https://evil.test/a.mp3"/></svg>`},
		{"video_tag", `<svg xmlns="http://www.w3.org/2000/svg"><video src="https://evil.test/v.mp4"/></svg>`},
		{"canvas_tag", `<svg xmlns="http://www.w3.org/2000/svg"><canvas/></svg>`},

		// Inline style & presentation attribute attacks
		{"style_fill_url_https", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: url(https://evil.test/x)" /></svg>`},
		{"style_css_escape_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="background: \75rl(https://evil.test/x)" /></svg>`},
		{"style_fill_css_escape_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: \75rl(https://evil.test/x)" /></svg>`},
		{"style_css_comment_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: u/*x*/rl(https://evil.test/x)" /></svg>`},
		{"style_expression", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: expression(alert(1))" /></svg>`},
		{"style_behavior", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="behavior: url(#default#VML)" /></svg>`},
		{"style_moz_binding", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="-moz-binding: url(#xss)" /></svg>`},
		{"style_data_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: url(data:image/svg+xml;base64,PHN2Zz4=)" /></svg>`},
		{"style_relative_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: url(/api/v1/secret)" /></svg>`},
		{"style_second_url_external", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: url(#ok) url(https://evil.test/x)" /></svg>`},
		{"style_unclosed_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: url(#ok" /></svg>`},
		{"style_import", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="@import 'https://evil.test/x.css'; fill: red" /></svg>`},
		{"attr_filter_external_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect filter="url(https://evil.test/f.svg#f)"/></svg>`},
		{"attr_clip_path_relative_file", `<svg xmlns="http://www.w3.org/2000/svg"><rect clip-path="url(other.svg#c)"/></svg>`},
		{"attr_mask_data_url", `<svg xmlns="http://www.w3.org/2000/svg"><rect mask="url(data:text/html,evil)"/></svg>`},
		{"attr_fill_invalid_fragment_id", `<svg xmlns="http://www.w3.org/2000/svg"><rect fill="url(#123bad)"/></svg>`},
		{"attr_src_on_rect", `<svg xmlns="http://www.w3.org/2000/svg"><rect src="https://evil.test/x"/></svg>`},
		{"attr_href_on_rect", `<svg xmlns="http://www.w3.org/2000/svg"><rect href="#local"/></svg>`},
		{"duplicate_attribute", `<svg xmlns="http://www.w3.org/2000/svg"><rect fill="red" fill="blue"/></svg>`},

		// Namespace, root, and well-formedness attacks
		{"wrong_root_element", `<html xmlns="http://www.w3.org/1999/xhtml"><svg/></html>`},
		{"wrong_svg_namespace", `<svg xmlns="http://www.w3.org/1999/xhtml"><rect/></svg>`},
		{"second_root_element", `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg><svg xmlns="http://www.w3.org/2000/svg"/>`},
		{"trailing_text_after_root", `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>trailing`},
		{"leading_text_before_root", `leading<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`},
		{"truncated_xml", `<svg xmlns="http://www.w3.org/2000/svg"><rect width="10"`},
		{"unclosed_svg", `<svg xmlns="http://www.w3.org/2000/svg"><g><rect/></g>`},
		{"mismatched_tags", `<svg xmlns="http://www.w3.org/2000/svg"><g></rect></svg>`},
		{"empty_input", ``},
		{"whitespace_only", `   `},
		{"nul_byte", "<svg xmlns=\"http://www.w3.org/2000/svg\"><rect/>\x00</svg>"},
		{"invalid_comment_double_dash", `<svg xmlns="http://www.w3.org/2000/svg"><!-- bad -- comment --><rect/></svg>`},

		// DoS limits
		{"excessive_nesting_depth", deeplyNestedSVG},
		{"excessive_token_count", tooManyTokens},
		{"oversized_payload", oversized},
	}

	for _, tc := range unsafeCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if isStaticSafeSVG(tc.svg) {
				t.Errorf("expected isStaticSafeSVG to reject %s", tc.name)
			}
		})
	}
}

func TestGenerateSafeSVGIntegrationAndTextPreviewValidity(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	mgr := NewManager(env.db, env.blobs, env.thumbsDir, 10<<20, discardLogger())
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}

	// Verify an SVG with XXE / PI bypass is rejected by Manager end-to-end.
	xxeSVG, err := env.files.UploadFile(
		ctx, env.ownerID, nil, "xxe.svg",
		strings.NewReader(`<?xml-stylesheet type="text/xsl" href="https://evil.test/x.xsl"?><svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`),
	)
	if err != nil {
		t.Fatalf("upload xxe svg: %v", err)
	}
	mgr.ProcessFile(ctx, xxeSVG)
	if _, err := mgr.OpenThumbnail(ctx, env.ownerID, xxeSVG.ID); err == nil {
		t.Fatalf("expected SVG with xml-stylesheet PI to be rejected")
	}

	// Verify text preview SVG generated internally by Nexxa passes strict XML allowlist.
	txtFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "script.html", "<script>alert('xss')</script>\n&amp; line 2")
	if err != nil {
		t.Fatalf("create text file: %v", err)
	}
	mgr.ProcessFile(ctx, txtFile)
	c, err := mgr.OpenThumbnail(ctx, env.ownerID, txtFile.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail text preview: %v", err)
	}
	raw, err := io.ReadAll(c.File)
	_ = c.File.Close()
	if err != nil {
		t.Fatalf("read text preview svg: %v", err)
	}
	if !isStaticSafeSVG(string(raw)) {
		t.Fatalf("internally generated text preview SVG failed strict isStaticSafeSVG validation: %s", string(raw))
	}
}
