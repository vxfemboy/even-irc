import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

describe('Dashboard Widget bundle constraints', () => {
  const widgetDir = resolve(__dirname, '../public/widget');
  const manifest = JSON.parse(readFileSync(resolve(widgetDir, 'manifest.json'), 'utf8'));
  const layout = JSON.parse(readFileSync(resolve(widgetDir, 'layout.json'), 'utf8'));

  it('enforces interval >= 60, notify.interval >= 60, bindings, and <= 32 UTF-8 byte defaultData strings', () => {
    expect(manifest.data.interval).toBeGreaterThanOrEqual(60);
    expect(manifest.notify.interval).toBeGreaterThanOrEqual(60);
    for (const c of [...layout.card.textObject, ...layout.expanded.textObject]) {
      expect(manifest.bindings[c.containerName]).toBeDefined();
    }
    const enc = new TextEncoder();
    for (const [k, v] of Object.entries(manifest.defaultData.response)) {
      expect(enc.encode(String(v)).length, `defaultData.${k}`).toBeLessThanOrEqual(32);
    }
  });

  it('fits card within 352x288 and expanded within 576x288', () => {
    expect(layout.card.containerTotalNum).toBe(layout.card.textObject.length + layout.card.imageObject.length);
    for (const c of layout.card.textObject) {
      expect(c.xPosition + c.width).toBeLessThanOrEqual(352);
      expect(c.yPosition + c.height).toBeLessThanOrEqual(288);
    }
    expect(layout.expanded.containerTotalNum).toBe(layout.expanded.textObject.length + layout.expanded.imageObject.length);
    for (const c of layout.expanded.textObject) {
      expect(c.xPosition + c.width).toBeLessThanOrEqual(576);
      expect(c.yPosition + c.height).toBeLessThanOrEqual(288);
    }
  });
});
