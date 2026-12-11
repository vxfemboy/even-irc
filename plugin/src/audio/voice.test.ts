import { describe, expect, it, vi } from 'vitest';
import { MAX_RECORDING_BYTES, MIN_RECORDING_BYTES } from './wav';
import { VoiceController } from './voice';

describe('VoiceController', () => {
  it('supports confirm mode (default) and guarantees audioControl(false)', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    const transcribe = vi.fn().mockResolvedValue('hello channel');
    const onSend = vi.fn();
    const onState = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState,
      getMode: () => 'confirm',
    });

    await vc.startRecording('#even');
    expect(vc.state.kind).toBe('recording');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();

    expect(audioControl).toHaveBeenLastCalledWith(false);
    expect(vc.state).toEqual({ kind: 'confirming', transcript: 'hello channel', target: '#even' });

    vc.confirmSend();
    expect(onSend).toHaveBeenCalledWith('#even', 'hello channel');
    expect(vc.state.kind).toBe('idle');
  });

  it('sends immediately in instant mode and ignores <300ms taps', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    const transcribe = vi.fn().mockResolvedValue('fast reply');
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'instant',
    });

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(100)); // too short
    await vc.stopAndTranscribe();
    expect(transcribe).not.toHaveBeenCalled();
    expect(vc.state.kind).toBe('notice');

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();
    expect(onSend).toHaveBeenCalledWith('#even', 'fast reply');
    expect(vc.state).toEqual({ kind: 'notice', message: 'Sent' });
  });

  it('supports cancelConfirm without sending', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    const transcribe = vi.fn().mockResolvedValue('discard me');
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'confirm',
    });

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();
    expect(vc.state.kind).toBe('confirming');

    vc.cancelConfirm();
    expect(onSend).not.toHaveBeenCalled();
    expect(vc.state.kind).toBe('idle');
  });

  it('continues if audioControl(false) rejects and reports empty or failed STT', async () => {
    const audioControl = vi
      .fn()
      .mockResolvedValueOnce(true)
      .mockRejectedValueOnce(new Error('already closed'))
      .mockResolvedValueOnce(true)
      .mockResolvedValueOnce(true);
    const transcribe = vi.fn().mockResolvedValueOnce('   ').mockRejectedValueOnce(new Error('network'));
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'confirm',
    });

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();
    expect(vc.state).toEqual({ kind: 'notice', message: 'No speech detected' });

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();
    expect(vc.state).toEqual({ kind: 'notice', message: 'STT error' });
    expect(onSend).not.toHaveBeenCalled();
  });

  it('caps recorded PCM at MAX_RECORDING_BYTES and ignores chunks outside recording state', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    const transcribe = vi.fn().mockResolvedValue('capped');

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend: () => {},
      onState: () => {},
      getMode: () => 'confirm',
    });

    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();
    expect(transcribe).not.toHaveBeenCalled();

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MAX_RECORDING_BYTES));
    vc.pushPcm(new Uint8Array(1024));
    await vc.stopAndTranscribe();

    expect(transcribe).toHaveBeenCalledTimes(1);
    expect(transcribe.mock.calls[0][0].byteLength).toBe(MAX_RECORDING_BYTES);
  });

  it('transitions to Mic error notice when audioControl(true) returns false or throws', async () => {
    const audioControl = vi
      .fn()
      .mockResolvedValueOnce(false)
      .mockRejectedValueOnce(new Error('mic denied'));

    const vc = new VoiceController({
      audioControl,
      transcribe: vi.fn(),
      onSend: vi.fn(),
      onState: () => {},
      getMode: () => 'confirm',
    });

    await vc.startRecording('#even');
    expect(vc.state).toEqual({ kind: 'notice', message: 'Mic error' });

    await vc.startRecording('#even');
    expect(vc.state).toEqual({ kind: 'notice', message: 'Mic error' });
  });

  it('discards stale transcription from overlapping sessions and preserves original target', async () => {
    let resolveFirst!: (text: string) => void;
    let resolveSecond!: (text: string) => void;
    const transcribe = vi
      .fn()
      .mockImplementationOnce(() => new Promise<string>((r) => { resolveFirst = r; }))
      .mockImplementationOnce(() => new Promise<string>((r) => { resolveSecond = r; }));
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'instant',
    });

    await vc.startRecording('#first');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    const stopFirst = vc.stopAndTranscribe();
    await Promise.resolve();

    // Start a second session targeting #second while first transcribe is still in flight
    await vc.startRecording('#second');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    const stopSecond = vc.stopAndTranscribe();
    await Promise.resolve();

    // Stale first transcription resolves after second session started
    resolveFirst('stale message');
    await stopFirst;
    expect(onSend).not.toHaveBeenCalled();
    expect(vc.state.kind).toBe('transcribing');

    // Second transcription resolves and sends to #second
    resolveSecond('fresh message');
    await stopSecond;
    expect(onSend).toHaveBeenCalledTimes(1);
    expect(onSend).toHaveBeenCalledWith('#second', 'fresh message');
  });

  it('discards in-flight transcription if cancelConfirm is called while transcribing', async () => {
    let resolveTranscribe!: (text: string) => void;
    const transcribe = vi.fn().mockImplementationOnce(() => new Promise<string>((r) => { resolveTranscribe = r; }));
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'instant',
    });

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    const stopPromise = vc.stopAndTranscribe();

    // Wait a microtask so stopAndTranscribe enters 'transcribing'
    await Promise.resolve();
    expect(vc.state.kind).toBe('transcribing');

    vc.cancelConfirm();
    expect(vc.state.kind).toBe('idle');

    resolveTranscribe('too late');
    await stopPromise;
    expect(onSend).not.toHaveBeenCalled();
    expect(vc.state.kind).toBe('idle');
  });

  it('surfaces Offline · Not sent notice when onSend returns false in instant and confirm modes', async () => {
    const onSend = vi.fn().mockReturnValue(false);
    const vcInstant = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hello'),
      onSend,
      onState: () => {},
      getMode: () => 'instant',
    });

    await vcInstant.startRecording('#even');
    vcInstant.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vcInstant.stopAndTranscribe();
    expect(vcInstant.state).toEqual({ kind: 'notice', message: 'Offline · Not sent' });

    const vcConfirm = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hello confirm'),
      onSend,
      onState: () => {},
      getMode: () => 'confirm',
    });

    await vcConfirm.startRecording('#even');
    vcConfirm.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vcConfirm.stopAndTranscribe();
    expect(vcConfirm.state.kind).toBe('confirming');
    vcConfirm.confirmSend();
    expect(vcConfirm.state).toEqual({ kind: 'notice', message: 'Offline · Not sent' });
  });

  it('cancelActive stops recording, clears chunks, and aborts in-flight transcription', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    let resolveTranscribe!: (text: string) => void;
    const transcribe = vi.fn().mockImplementation(() => new Promise<string>((r) => { resolveTranscribe = r; }));
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'instant',
    });

    // No-op when idle
    await vc.cancelActive();
    expect(audioControl).not.toHaveBeenCalled();

    // Cancel while recording closes mic and discards chunks
    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.cancelActive();
    expect(audioControl).toHaveBeenLastCalledWith(false);
    expect(vc.state.kind).toBe('idle');
    // Subsequent stopAndTranscribe is a no-op with cleared chunks
    await vc.stopAndTranscribe();
    expect(transcribe).not.toHaveBeenCalled();

    // Cancel while transcribing increments sessionId so stale transcript is ignored
    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    const stopPromise = vc.stopAndTranscribe();
    await Promise.resolve();
    expect(vc.state.kind).toBe('transcribing');

    const audioCallsBefore = audioControl.mock.calls.length;
    await vc.cancelActive();
    expect(audioControl.mock.calls.length).toBe(audioCallsBefore); // already closed before transcribing
    expect(vc.state.kind).toBe('idle');

    resolveTranscribe('stale');
    await stopPromise;
    expect(onSend).not.toHaveBeenCalled();
    expect(vc.state.kind).toBe('idle');
  });
});
