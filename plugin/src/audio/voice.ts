import { concatPcmChunks, MAX_RECORDING_BYTES, MIN_RECORDING_BYTES } from './wav';

export type VoiceSendMode = 'confirm' | 'instant';

export type VoiceState =
  | { kind: 'idle' }
  | { kind: 'recording' }
  | { kind: 'transcribing' }
  | { kind: 'confirming'; transcript: string; target: string }
  | { kind: 'notice'; message: string };

export interface VoiceDeps {
  audioControl: (isOpen: boolean) => Promise<boolean>;
  transcribe: (pcm: Uint8Array) => Promise<string>;
  onSend: (target: string, text: string) => boolean | void;
  onState: (state: VoiceState) => void;
  getMode: () => VoiceSendMode;
}

export class VoiceController {
  private _state: VoiceState = { kind: 'idle' };
  private chunks: Uint8Array[] = [];
  private totalBytes = 0;
  private target = '';
  private sessionId = 0;

  constructor(private deps: VoiceDeps) {}

  get state(): VoiceState {
    return this._state;
  }

  private setState(next: VoiceState): void {
    this._state = next;
    this.deps.onState(next);
  }

  async startRecording(target: string): Promise<void> {
    const session = ++this.sessionId;
    this.target = target;
    this.chunks = [];
    this.totalBytes = 0;
    this.setState({ kind: 'recording' });
    try {
      const ok = await this.deps.audioControl(true);
      if (session !== this.sessionId) return;
      if (!ok) {
        this.setState({ kind: 'notice', message: 'Mic error' });
      }
    } catch {
      if (session !== this.sessionId) return;
      this.setState({ kind: 'notice', message: 'Mic error' });
    }
  }

  pushPcm(chunk: Uint8Array): void {
    if (this._state.kind !== 'recording') return;
    if (this.totalBytes >= MAX_RECORDING_BYTES) return;
    this.chunks.push(chunk);
    this.totalBytes += chunk.byteLength;
  }

  async stopAndTranscribe(): Promise<void> {
    if (this._state.kind !== 'recording') return;
    const session = ++this.sessionId;
    const target = this.target;
    const pcm = concatPcmChunks(this.chunks);
    this.chunks = [];
    this.totalBytes = 0;
    try {
      await this.deps.audioControl(false);
    } catch {
      // ensure we continue even if host reports already closed
    }
    if (session !== this.sessionId) return;

    if (pcm.byteLength < MIN_RECORDING_BYTES) {
      this.setState({ kind: 'notice', message: 'Hold longer to speak' });
      return;
    }

    this.setState({ kind: 'transcribing' });
    try {
      const text = (await this.deps.transcribe(pcm)).trim();
      if (session !== this.sessionId) return;
      if (!text) {
        this.setState({ kind: 'notice', message: 'No speech detected' });
        return;
      }
      if (this.deps.getMode() === 'instant') {
        const sent = this.deps.onSend(target, text) !== false;
        this.setState(
          sent ? { kind: 'notice', message: 'Sent' } : { kind: 'notice', message: 'Offline · Not sent' },
        );
      } else {
        this.setState({ kind: 'confirming', transcript: text, target });
      }
    } catch {
      if (session !== this.sessionId) return;
      this.setState({ kind: 'notice', message: 'STT error' });
    }
  }

  confirmSend(): void {
    if (this._state.kind !== 'confirming') return;
    const { target, transcript } = this._state;
    const sent = this.deps.onSend(target, transcript) !== false;
    this.setState(sent ? { kind: 'idle' } : { kind: 'notice', message: 'Offline · Not sent' });
  }

  cancelConfirm(): void {
    ++this.sessionId;
    this.setState({ kind: 'idle' });
  }

  async cancelActive(): Promise<void> {
    if (this._state.kind !== 'recording' && this._state.kind !== 'transcribing') return;
    const wasRecording = this._state.kind === 'recording';
    ++this.sessionId;
    this.chunks = [];
    this.totalBytes = 0;
    this.setState({ kind: 'idle' });
    if (wasRecording) {
      try {
        await this.deps.audioControl(false);
      } catch {
        // ensure cleanup completes even if host already closed mic
      }
    }
  }
}
