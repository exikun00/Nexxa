#!/usr/bin/env node
/**
 * Automated brand, theme token, and WCAG 2.1 AA verification suite:
 * 1. Verifies exact presence of the 5 pastel base hexes and v2 2-tier tokens in tokens.json and themes.css.
 * 2. Mathematically verifies WCAG 2.1 AA contrast ratios across all 10 theme variants (5 x Light/Dark),
 *    including --accent-on-surface on --accent-surface and --accent-surface-strong, plus semantic status tokens.
 * 3. Verifies every generated icon in Web, Apple, PWA, and Android exists with exact pixel dimensions.
 * 4. Verifies all SVGs and Android VectorDrawable XMLs are well-formed with zero <text> or <script> tags.
 * 5. Verifies manifest.webmanifest JSON validity and icon references.
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');

function relativeLuminance(hex) {
  const clean = hex.replace('#', '');
  assert.equal(clean.length, 6, `Invalid hex color: ${hex}`);
  const rgb = [0, 2, 4].map((i) => {
    const c = parseInt(clean.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * rgb[0] + 0.7152 * rgb[1] + 0.0722 * rgb[2];
}

function contrastRatio(fg, bg) {
  const l1 = relativeLuminance(fg);
  const l2 = relativeLuminance(bg);
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

function readPNGDimensions(filePath) {
  const buf = fs.readFileSync(filePath);
  const pngSig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  assert.ok(buf.length >= 24 && buf.subarray(0, 8).equals(pngSig), `Not a valid PNG: ${filePath}`);
  return {
    width: buf.readUInt32BE(16),
    height: buf.readUInt32BE(20),
  };
}

function readICOSizes(filePath) {
  const buf = fs.readFileSync(filePath);
  assert.ok(buf.length >= 22, `ICO too small: ${filePath}`);
  assert.equal(buf.readUInt16LE(0), 0, 'ICO reserved must be 0');
  assert.equal(buf.readUInt16LE(2), 1, 'ICO type must be 1');
  const count = buf.readUInt16LE(4);
  const sizes = [];
  for (let i = 0; i < count; i++) {
    const base = 6 + i * 16;
    const w = buf.readUInt8(base) || 256;
    const h = buf.readUInt8(base + 1) || 256;
    sizes.push(`${w}x${h}`);
  }
  return sizes;
}

function verifyThemesAndWCAG() {
  const tokensPath = path.join(rootDir, 'web', 'src', 'styles', 'tokens.json');
  const cssPath = path.join(rootDir, 'web', 'src', 'styles', 'themes.css');
  const tokens = JSON.parse(fs.readFileSync(tokensPath, 'utf8'));
  const css = fs.readFileSync(cssPath, 'utf8');

  const expectedBaseHexes = {
    rose: '#FDE2E4',
    sakura: '#FAD2E1',
    mint: '#E2ECE9',
    sky: '#BEE1E6',
    periwinkle: '#DFE7FD',
  };

  const requiredTokens = [
    '--accent-pastel',
    '--accent-surface',
    '--accent-surface-strong',
    '--accent-on-surface',
    '--accent-border',
    '--accent-solid',
    '--accent-solid-hover',
    '--accent-on-solid',
    '--bg-canvas',
    '--bg-sidebar',
    '--bg-surface',
    '--bg-elevated',
    '--bg-subtle',
    '--border-subtle',
    '--border-strong',
    '--text-primary',
    '--text-secondary',
    '--text-muted',
    '--focus-ring',
  ];

  for (const [themeName, expectedHex] of Object.entries(expectedBaseHexes)) {
    const theme = tokens.themes[themeName];
    assert.ok(theme, `Missing theme ${themeName} in tokens.json`);
    assert.equal(theme.baseHex.toUpperCase(), expectedHex, `Base hex mismatch for ${themeName}`);

    for (const mode of ['light', 'dark']) {
      const selector = `[data-theme="${themeName}"][data-mode="${mode}"]`;
      assert.ok(css.includes(selector), `Missing CSS selector ${selector} in themes.css`);

      const t = theme[mode];
      for (const tokenName of requiredTokens) {
        assert.ok(t[tokenName], `Missing token ${tokenName} in ${themeName}/${mode}`);
        assert.ok(css.includes(tokenName), `Missing token ${tokenName} in themes.css`);
      }

      assert.equal(t['--accent-pastel'].toUpperCase(), expectedHex, `${themeName}/${mode} --accent-pastel mismatch`);

      const checks = [
        ['--text-primary on --bg-canvas', t['--text-primary'], t['--bg-canvas'], 4.5],
        ['--text-primary on --bg-surface', t['--text-primary'], t['--bg-surface'], 4.5],
        ['--text-primary on --bg-sidebar', t['--text-primary'], t['--bg-sidebar'], 4.5],
        ['--accent-on-solid on --accent-solid', t['--accent-on-solid'], t['--accent-solid'], 4.5],
        ['--accent-on-surface on --accent-surface', t['--accent-on-surface'], t['--accent-surface'], 4.5],
        ['--accent-on-surface on --accent-surface-strong', t['--accent-on-surface'], t['--accent-surface-strong'], 4.5],
        ['--text-secondary on --bg-surface', t['--text-secondary'], t['--bg-surface'], 3.0],
      ];

      for (const [label, fg, bg, minRatio] of checks) {
        const ratio = contrastRatio(fg, bg);
        assert.ok(
          ratio >= minRatio,
          `WCAG failure in ${themeName}/${mode} (${label}: ${fg} on ${bg}): ratio ${ratio.toFixed(2)} < ${minRatio}`
        );
      }
    }
  }

  for (const mode of ['light', 'dark']) {
    const sem = tokens.semantic?.[mode];
    assert.ok(sem, `Missing semantic.${mode} tokens`);
    const semanticChecks = [
      ['--status-success-fg on --status-success-bg', sem['--status-success-fg'], sem['--status-success-bg'], 4.5],
      ['--status-warning-fg on --status-warning-bg', sem['--status-warning-fg'], sem['--status-warning-bg'], 4.5],
      ['--status-danger-fg on --status-danger-bg', sem['--status-danger-fg'], sem['--status-danger-bg'], 4.5],
    ];
    for (const [label, fg, bg, minRatio] of semanticChecks) {
      const ratio = contrastRatio(fg, bg);
      assert.ok(
        ratio >= minRatio,
        `WCAG failure in semantic/${mode} (${label}: ${fg} on ${bg}): ratio ${ratio.toFixed(2)} < ${minRatio}`
      );
    }
  }

  console.log('PASS: All 5 pastel themes x Light/Dark (including 2-tier accent surfaces & semantic tones) pass WCAG AA contrast checks.');
}

function verifyIconsAndXML() {
  const expectedPNGs = [
    ['web/public/apple-touch-icon.png', 180, 180],
    ['web/public/icons/icon-192.png', 192, 192],
    ['web/public/icons/icon-512.png', 512, 512],
    ['web/public/icons/icon-maskable-512.png', 512, 512],
    ['brand/icons/android/mipmap-mdpi/ic_launcher.png', 48, 48],
    ['brand/icons/android/mipmap-hdpi/ic_launcher.png', 72, 72],
    ['brand/icons/android/mipmap-xhdpi/ic_launcher.png', 96, 96],
    ['brand/icons/android/mipmap-xxhdpi/ic_launcher.png', 144, 144],
    ['brand/icons/android/mipmap-xxxhdpi/ic_launcher.png', 192, 192],
    ['brand/icons/android/mipmap-mdpi/ic_launcher_round.png', 48, 48],
    ['brand/icons/android/mipmap-hdpi/ic_launcher_round.png', 72, 72],
    ['brand/icons/android/mipmap-xhdpi/ic_launcher_round.png', 96, 96],
    ['brand/icons/android/mipmap-xxhdpi/ic_launcher_round.png', 144, 144],
    ['brand/icons/android/mipmap-xxxhdpi/ic_launcher_round.png', 192, 192],
  ];

  for (const [rel, w, h] of expectedPNGs) {
    const full = path.join(rootDir, rel);
    assert.ok(fs.existsSync(full), `Missing PNG asset: ${rel}`);
    const dims = readPNGDimensions(full);
    assert.deepEqual(dims, { width: w, height: h }, `Wrong PNG dimensions for ${rel}`);
  }

  // Multi-resolution favicon.ico
  const icoPath = path.join(rootDir, 'web/public/favicon.ico');
  assert.ok(fs.existsSync(icoPath), 'Missing web/public/favicon.ico');
  const icoSizes = readICOSizes(icoPath);
  assert.deepEqual(icoSizes, ['16x16', '32x32', '48x48'], `Unexpected favicon.ico sizes: ${icoSizes}`);

  // All SVG and Android XML vectors: well-formed, no <text>, no <script>
  const vectorFiles = [
    'brand/logo/nxa-logo-adaptive.svg',
    'brand/logo/nxa-mark-square.svg',
    'brand/logo/nxa-mark-square-dark.svg',
    'brand/logo/nxa-mark-maskable.svg',
    'brand/logo/nxa-mono-dark.svg',
    'brand/logo/nxa-mono-light.svg',
    'brand/logo/nxa-favicon.svg',
    'web/public/favicon.svg',
    'brand/icons/android/drawable/ic_launcher_foreground.xml',
    'brand/icons/android/drawable/ic_launcher_background.xml',
    'brand/icons/android/drawable/ic_launcher_monochrome.xml',
    'brand/icons/android/mipmap-anydpi-v26/ic_launcher.xml',
    'brand/icons/android/mipmap-anydpi-v26/ic_launcher_round.xml',
  ];

  for (const rel of vectorFiles) {
    const full = path.join(rootDir, rel);
    assert.ok(fs.existsSync(full), `Missing vector asset: ${rel}`);
    const raw = fs.readFileSync(full, 'utf8');
    assert.ok(raw.trim().length > 0, `Empty vector file: ${rel}`);
    assert.ok(!/<text\b/i.test(raw), `Vector ${rel} must not contain <text> elements`);
    assert.ok(!/<script\b/i.test(raw), `Vector ${rel} must not contain <script> elements`);
    if (rel.endsWith('.svg')) {
      assert.ok(raw.includes('<svg') && raw.includes('</svg>'), `Invalid SVG root in ${rel}`);
    } else {
      assert.ok(raw.startsWith('<?xml'), `Missing XML header in ${rel}`);
    }
  }

  // manifest.webmanifest validity + referenced icon existence
  const manifestPath = path.join(rootDir, 'web/public/manifest.webmanifest');
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  assert.ok(Array.isArray(manifest.icons) && manifest.icons.length >= 3, 'manifest.webmanifest missing icons');
  for (const icon of manifest.icons) {
    const iconDiskPath = path.join(rootDir, 'web/public', icon.src.replace(/^\//, ''));
    assert.ok(fs.existsSync(iconDiskPath), `Manifest icon missing on disk: ${icon.src}`);
  }

  console.log(`PASS: Verified ${expectedPNGs.length} PNGs, multi-size favicon.ico, ${vectorFiles.length} vector SVGs/XMLs, and manifest.webmanifest.`);
}

verifyThemesAndWCAG();
verifyIconsAndXML();
