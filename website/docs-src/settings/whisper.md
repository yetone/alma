# On-device speech input

In **Settings → Voice**, turn on **Enable speech input**. Pick a provider and download a model. Use the microphone in the composer or press `Cmd/Ctrl+Shift+V` to start and stop dictation.

## On-device TinyASR

On desktop, choose **On-device TinyASR** and select the language you will speak. Click **Download** next to the language pack. The first download includes the [TinyASR runtime](https://github.com/dkaraush/tinyasr) and a voice activity detector. After installation, dictation works offline.

- Simplified and Traditional Chinese share one Mandarin pack (38.2 MiB including the runtime). Choose **粵語** for Cantonese.
- **Test recognition** uses Alma’s Mandarin sample and appears for Mandarin. For other languages, dictate a sentence into the composer.
- Deleting a pack removes it for all the languages listed on its row. Switching back to **On-device Whisper** keeps the previous Whisper model and language.

## On-device Whisper

### Selected Model

Choose which downloaded Whisper model to use for transcription.

::: tip
You must download at least one model before you can use voice input.
:::

### Language

Select the language for transcription:
- **Auto Detect**: Automatically detect the spoken language
- Or choose a specific language for better accuracy

Supported languages include: English, Chinese, Japanese, Korean, German, French, Spanish, Portuguese, Russian, Italian, and many more.

## Available Models

Download Whisper models based on your needs:

| Model | Size | Speed | Accuracy | Best For |
|-------|------|-------|----------|----------|
| **Large V3 Turbo** (Recommended) | 1.6 GB | Fast | High | Best overall choice |
| Tiny | 75 MB | Fastest | Low | Quick tests, limited storage |
| Tiny (English) | 75 MB | Fastest | Low | English only, fastest |
| Base | 142 MB | Very Fast | Medium | Daily use, balanced |
| Base (English) | 142 MB | Very Fast | Medium | English only |
| Small | 466 MB | Fast | Good | Most users |
| Small (English) | 466 MB | Fast | Good | English only |
| Medium | 1.5 GB | Medium | High | High accuracy needs |
| Medium (English) | 1.5 GB | Medium | High | English only |
| Large V3 | 3.1 GB | Slow | Highest | Best accuracy |

### English-Only Models

Models with "(English)" suffix are optimized for English and may provide better accuracy for English speech, but cannot transcribe other languages.

## Managing Models

### Downloading a Model

1. Find the model you want in the Available Models list
2. Click the **Download** button
3. Wait for the download to complete
4. The model will show a checkmark when ready

Download progress shows:
- Percentage complete
- Download speed
- Estimated time remaining

### Deleting a Model

1. Click the delete (trash) icon next to a downloaded model
2. Confirm the deletion

::: warning
If you delete the currently selected model, Alma will switch to another available model or disable Whisper if no models remain.
:::

## Usage

Once configured:

1. Click the microphone icon in the chat input, or use the keyboard shortcut
2. Speak clearly into your microphone
3. Your speech will be transcribed and inserted into the input field
4. Edit if needed, then send your message
