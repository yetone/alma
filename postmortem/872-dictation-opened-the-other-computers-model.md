# 872: Dictating into another computer's chat opened that computer's model file

2027-01-01 · GitHub issue (henryc444) · desktop, speech input

## What happened

Two Macs are paired and both have a Whisper model downloaded. With one of the
host's chats open on the client, pressing the mic failed every time with
"Failed to initialize whisper context", on the GPU and again on the CPU. In the
client's own chats the same model worked.

## Cause

A chat on another computer is drawn by a child `App` whose `client` and
settings are that computer's. Dictation asked that `client` for the model
folder (`/api/whisper/models` → `modelsDir`) and read `whisper.model` from
those settings, then gave the path to a Whisper helper that runs on the
computer with the microphone. The folder is under the other computer's home,
so the file wasn't there.

The Speech Input page had already been decided the other way: in a remote
chat's Settings it opens this computer's page, because the microphone is here.
So the page the user could see and the settings dictation read were two
different computers'.

## Fix

Speech input has one owner, `spHost()`: this computer's `App`, from any chat.
The switch, the provider, the model, the language, the server that
transcribes and the helper with the model loaded all come from it. The helper
is shared by the chats of a window, so moving between computers doesn't load
the model again.

A computer with no Alma server of its own uses the chat's computer, as before,
for cloud providers. With a model on that computer's disk it now says that
this one has none, instead of trying to open the path.

## Checks

`speech_remote_test.go`: two servers with different model folders and
settings. A dictation in the other computer's chat opens this computer's
model, asks the other computer nothing, and leaves one helper for both chats;
the switch and the cloud provider are this computer's; without a server here
no helper is started and the message says why.

## Not covered

Not tried with two real Macs. The phones have dictation code of their own,
which this doesn't touch.

## Lesson

A path in a server's answer is a path on that server's disk. Whatever opens a
file, a microphone or a device on this computer has to ask this computer's
server for it, and the page that sets it up has to belong to the same one.
