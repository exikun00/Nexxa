#!/usr/bin/env node
/**
 * Reproducible icon pack generator for Nexxa ("nXa").
 * Rasterizes master SVGs from brand/logo/ into Web, Apple Touch, PWA, and Android mipmap PNG/ICO assets.
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { Resvg } from '@resvg/resvg-js';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');

const logoDir = path.join(rootDir, 'brand', 'logo');
const webPublicDir = path.join(rootDir, 'web', 'public');
const webIconsDir = path.join(webPublicDir, 'icons');
const androidIconsDir = path.join(rootDir, 'brand', 'icons', 'android');

function ensureDir(dir) {
  fs.mkdirSync(dir, { recursive: true });
}

function renderSVG(svgString, size) {
  const resvg = new Resvg(svgString, {
    fitTo: { mode: 'width', value: size },
    shapeRendering: 2, // geometricPrecision
  });
  const rendered = resvg.render();
  return Buffer.from(rendered.asPng());
}

/**
 * Packs multiple PNG buffers into a standard multi-resolution ICO file (PNG-in-ICO, Vista+/modern standard).
 */
function buildICO(pngEntries) {
  const count = pngEntries.length;
  const headerSize = 6;
  const dirEntrySize = 16;
  let offset = headerSize + count * dirEntrySize;

  const header = Buffer.alloc(headerSize);
  header.writeUInt16LE(0, 0); // reserved
  header.writeUInt16LE(1, 2); // type: 1 = ICO
  header.writeUInt16LE(count, 4);

  const dirEntries = [];
  const bodies = [];

  for (const { size, png } of pngEntries) {
    const entry = Buffer.alloc(dirEntrySize);
    entry.writeUInt8(size >= 256 ? 0 : size, 0); // width
    entry.writeUInt8(size >= 256 ? 0 : size, 1); // height
    entry.writeUInt8(0, 2); // color palette
    entry.writeUInt8(0, 3); // reserved
    entry.writeUInt16LE(1, 4); // color planes
    entry.writeUInt16LE(32, 6); // bits per pixel
    entry.writeUInt32LE(png.length, 8); // image size
    entry.writeUInt32LE(offset, 12); // image offset
    offset += png.length;
    dirEntries.push(entry);
    bodies.push(png);
  }

  return Buffer.concat([header, ...dirEntries, ...bodies]);
}

function buildCircularSVG(maskableSVG) {
  // Clips the full-bleed pastel maskable mark into a crisp circle for ic_launcher_round.png
  return maskableSVG.replace(
    '<rect x="0" y="0" width="512" height="512" fill="url(#nexxa-maskable-bg)"/>',
    '<clipPath id="round-clip"><circle cx="256" cy="256" r="244"/></clipPath><g clip-path="url(#round-clip)"><rect x="0" y="0" width="512" height="512" fill="url(#nexxa-maskable-bg)"/>'
  ).replace('</svg>', '</g></svg>');
}

function main() {
  ensureDir(webPublicDir);
  ensureDir(webIconsDir);

  const squareSVG = fs.readFileSync(path.join(logoDir, 'nxa-mark-square.svg'), 'utf8');
  const maskableSVG = fs.readFileSync(path.join(logoDir, 'nxa-mark-maskable.svg'), 'utf8');
  const faviconSVG = fs.readFileSync(path.join(logoDir, 'nxa-favicon.svg'), 'utf8');
  // Static light version of favicon SVG for ICO rasterization (resvg ignores prefers-color-scheme media query cleanly,
  // explicitly resolve the light colors so ICO is guaranteed crisp)
  const faviconLightSVG = faviconSVG
    .replace('<rect class="bg"', '<rect fill="url(#fav-light-bg)"')
    .replaceAll('class="ink"', 'stroke="#1F2436"')
    .replaceAll('class="accent"', 'stroke="#3B52A3"');

  // 1. Web favicon.svg + multi-resolution favicon.ico (16, 32, 48)
  fs.copyFileSync(path.join(logoDir, 'nxa-favicon.svg'), path.join(webPublicDir, 'favicon.svg'));
  const icoSizes = [16, 32, 48];
  const icoEntries = icoSizes.map((size) => ({
    size,
    png: renderSVG(faviconLightSVG, size),
  }));
  fs.writeFileSync(path.join(webPublicDir, 'favicon.ico'), buildICO(icoEntries));

  // 2. Apple Touch Icon (180x180 opaque full-bleed square)
  fs.writeFileSync(path.join(webPublicDir, 'apple-touch-icon.png'), renderSVG(maskableSVG, 180));

  // 3. PWA Icons
  fs.writeFileSync(path.join(webIconsDir, 'icon-192.png'), renderSVG(squareSVG, 192));
  fs.writeFileSync(path.join(webIconsDir, 'icon-512.png'), renderSVG(squareSVG, 512));
  fs.writeFileSync(path.join(webIconsDir, 'icon-maskable-512.png'), renderSVG(maskableSVG, 512));

  // 4. Android mipmap density fallbacks (square + round)
  const roundSVG = buildCircularSVG(maskableSVG);
  const androidDensities = [
    { dir: 'mipmap-mdpi', size: 48 },
    { dir: 'mipmap-hdpi', size: 72 },
    { dir: 'mipmap-xhdpi', size: 96 },
    { dir: 'mipmap-xxhdpi', size: 144 },
    { dir: 'mipmap-xxxhdpi', size: 192 },
  ];

  for (const { dir, size } of androidDensities) {
    const outDir = path.join(androidIconsDir, dir);
    ensureDir(outDir);
    fs.writeFileSync(path.join(outDir, 'ic_launcher.png'), renderSVG(squareSVG, size));
    fs.writeFileSync(path.join(outDir, 'ic_launcher_round.png'), renderSVG(roundSVG, size));
  }

  console.log('Generated Nexxa ("nXa") icon pack successfully for Web, Apple, PWA, and Android.');
}

main();
