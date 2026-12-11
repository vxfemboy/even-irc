import { afterEach, describe, expect, it, vi } from 'vitest';
import { concatPcmChunks, MAX_RECORDING_BYTES, MIN_RECORDING_BYTES, uploadPcmToSTT } from './wav';

describe('concatPcmChunks', () => {
  it('concatenates chunks and enforces max byte cap', () => {
    const a = new Uint8Array([1, 2, 3]);
    const b = new Uint8Array([4, 5, 6]);
    expect(Array.from(concatPcmChunks([a, b], 5))).toEqual([1, 2, 3, 4, 5]);
    expect(MIN_RECORDING_BYTES).toBe(9600);
    expect(MAX_RECORDING_BYTES).toBe(1920000);
  });

  it('handles empty chunk list and zero maxBytes', () => {
    expect(Array.from(concatPcmChunks([]))).toEqual([]);
    expect(Array.from(concatPcmChunks([new Uint8Array([1, 2])], 0))).toEqual([]);
  });
});

describe('uploadPcmToSTT', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('uploads PCM bytes to companion /api/stt and trims returned text', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ text: '  hello world \n' }),
    });
    vi.stubGlobal('fetch', fetchMock);

    try {
      const pcm = new Uint8Array([1, 2, 3, 4]);
      const text = await uploadPcmToSTT('http://localhost:8787///', 'tok-123', pcm);

      expect(text).toBe('hello world');
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [url, init] = fetchMock.mock.calls[0];
      expect(url).toBe('http://localhost:8787/api/stt');
      expect(init.method).toBe('POST');
      expect(init.headers).toEqual({
        Authorization: 'Bearer tok-123',
        'Content-Type': 'audio/pcm',
      });
      expect(init.body).toBeInstanceOf(Blob);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('throws when the companion responds with an error status', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 502,
    });
    vi.stubGlobal('fetch', fetchMock);

    try {
      await expect(uploadPcmToSTT('http://localhost:8787', 'tok-123', new Uint8Array([1]))).rejects.toThrow(
        'STT failed (502)'
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('aborts uploadPcmToSTT after 15s timeout', async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => {
          reject(new DOMException('The operation was aborted', 'AbortError'));
        });
      });
    });
    vi.stubGlobal('fetch', fetchMock);

    const pending = uploadPcmToSTT('http://localhost:8787', 'tok-123', new Uint8Array([1, 2]));
    const assertion = expect(pending).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(15_000);
    await assertion;
  });
});
