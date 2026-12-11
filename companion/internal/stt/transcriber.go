package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Transcriber converts raw or WAV-encoded speech audio into text.
type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, contentType string) (string, error)
}

// OpenAICompatTranscriber posts audio to an OpenAI-compatible /v1/audio/transcriptions endpoint.
type OpenAICompatTranscriber struct {
	APIURL string
	APIKey string
	Model  string
	HTTP   *http.Client
}

// NewOpenAICompatTranscriber creates a transcriber targeting apiURL with an optional bearer token and model (defaults to "whisper-1").
func NewOpenAICompatTranscriber(apiURL, apiKey, model string) *OpenAICompatTranscriber {
	if model == "" {
		model = "whisper-1"
	}
	return &OpenAICompatTranscriber{
		APIURL: apiURL,
		APIKey: apiKey,
		Model:  model,
		HTTP:   &http.Client{Timeout: 15 * time.Second},
	}
}

// Transcribe wraps non-WAV PCM input into a 16 kHz mono WAV container and submits a multipart transcription request.
func (t *OpenAICompatTranscriber) Transcribe(ctx context.Context, audio []byte, contentType string) (string, error) {
	if t.APIURL == "" {
		return "", errors.New("STT_API_URL is not configured")
	}
	if len(audio) == 0 {
		return "", errors.New("empty audio")
	}
	if len(audio) > MaxAudioBytes {
		return "", fmt.Errorf("audio exceeds %d bytes", MaxAudioBytes)
	}
	wav := audio
	if !strings.Contains(strings.ToLower(contentType), "wav") && (len(audio) < 4 || string(audio[:4]) != "RIFF") {
		wav = WrapPCM16kMonoWAV(audio)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return "", err
	}
	if err := mw.WriteField("model", t.Model); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.APIURL, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if t.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+t.APIKey)
	}

	client := t.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("stt upstream %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	return strings.TrimSpace(parsed.Text), nil
}
