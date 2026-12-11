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
});
