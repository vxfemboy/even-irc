export const MIN_RECORDING_BYTES = 9600; // 300ms @ 16kHz 16-bit mono
export const MAX_RECORDING_BYTES = 1920000; // 60s @ 16kHz 16-bit mono

export function concatPcmChunks(chunks: Uint8Array[], maxBytes = MAX_RECORDING_BYTES): Uint8Array {
  const cap = Math.max(0, maxBytes);
  let total = 0;
  for (const c of chunks) {
    total = Math.min(cap, total + c.byteLength);
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const c of chunks) {
    if (offset >= total) break;
    const take = Math.min(c.byteLength, total - offset);
    out.set(c.subarray(0, take), offset);
    offset += take;
  }
  return out;
}

const STT_FETCH_TIMEOUT_MS = 15_000;

export async function uploadPcmToSTT(companionUrl: string, pairToken: string, pcm: Uint8Array): Promise<string> {
  const base = companionUrl.replace(/\/+$/, '');
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), STT_FETCH_TIMEOUT_MS);
  try {
    const resp = await fetch(`${base}/api/stt`, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${pairToken}`,
        'Content-Type': 'audio/pcm',
      },
      body: new Blob([pcm.slice()]),
      signal: controller.signal,
    });
    if (!resp.ok) {
      throw new Error(`STT failed (${resp.status})`);
    }
    const data = (await resp.json()) as { text?: string };
    return (data.text || '').trim();
  } finally {
    clearTimeout(timer);
  }
}
