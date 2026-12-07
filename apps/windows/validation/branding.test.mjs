import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { inflateSync } from 'node:zlib';

const assets = new URL('../Daemon.App/Assets/', import.meta.url);
const readAsset = name => fs.readFileSync(new URL(name, assets));
const catalog = JSON.parse(readAsset('Daemon/themes.json'));
const sizes = [16, 24, 32, 48, 64, 128, 256];

for (const { id, iconBackground } of catalog.themes) {
    test(`${id} ICO has clear corners at every Windows icon size`, () => {
        const ico = readAsset(`Daemon/${id}.ico`);
        assert.equal(ico.readUInt16LE(4), sizes.length);
        for (const [i, size] of sizes.entries()) {
            const at = 6 + 16 * i;
            const offset = ico.readUInt32LE(at + 12);
            const frame = ico.subarray(offset, offset + ico.readUInt32LE(at + 8));
            const label = `${id} ${size}px`;
            assert.equal(ico[at] || 256, size, label);
            assert.equal(frame.readUInt32BE(16), size, label);
            assert.equal(frame.readUInt32BE(20), size, label);
            assert.equal(frame[25], 6, `${label}: PNG must carry alpha`);
            assert.equal(ico.readUInt16LE(at + 6), 32, label);
            const chunks = [];
            for (let o = 8; o < frame.length;) {
                const n = frame.readUInt32BE(o);
                if (frame.toString('ascii', o + 4, o + 8) === 'IDAT') chunks.push(frame.subarray(o + 8, o + 8 + n));
                o += n + 12;
            }
            const pixels = inflateSync(Buffer.concat(chunks));
            const stride = 1 + size * 4;
            assert.equal(pixels.length, size * stride, label);
            for (let y = 0; y < size; y++) assert.equal(pixels[y * stride], 0, label);
            const pixel = (x, y) => pixels.subarray(y * stride + 1 + x * 4, y * stride + 5 + x * 4);
            for (const y of [0, size - 1]) for (const x of [0, size - 1]) {
                // At 16px the rounded tile covers a small fraction of the corner pixel.
                assert.ok(pixel(x, y)[3] <= (size === 16 ? 48 : 0), `${label}: corner ${x},${y}`);
            }
            const tile = Buffer.from(iconBackground.slice(1) + 'ff', 'hex');
            assert.deepEqual(pixel(size / 2, 0), tile, `${label}: opaque tile`);
            const edge = Array.from({ length: size }, (_, x) => pixel(x, 0)).find(p => p[3] >= 32 && p[3] < 255);
            assert.ok(edge, `${label}: antialiased edge`);
            assert.ok(edge.subarray(0, 3).every((channel, c) => Math.abs(channel - tile[c]) <= 2),
                `${label}: edge must not pick up a dark matte`);
        }
    });
}

test('standalone generator reproduces the transparent default Windows artwork', () => {
    const out = fs.mkdtempSync(path.join(os.tmpdir(), 'daemon-brand-'));
    try {
        const script = fileURLToPath(new URL('../generate-icons.mjs', import.meta.url));
        execFileSync(process.execPath, [script, out]);
        for (const ext of ['png', 'ico']) {
            const generated = fs.readFileSync(path.join(out, `Daemon.${ext}`));
            assert.ok(generated.equals(readAsset(`Daemon/${catalog.default}.${ext}`)), `default theme ${ext}`);
            assert.ok(generated.equals(readAsset(`Daemon.${ext}`)), `packaged default ${ext}`);
        }
    } finally {
        fs.rmSync(out, { recursive: true, force: true });
    }
});
