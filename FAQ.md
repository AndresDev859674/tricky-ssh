# FAQ (Frequently Asked Questions)
You have some questions? Well, in this Markdown, we're going to answer your questions.

## This its a exploit for actions?
No. We are actually running SSH and the Go `tricky-ssh-server` binary—which powers the web page, its PTY, and so on—within Actions. Public exposure: direct public IP is usually not reachable on hosted runners/NAT. The workflow exposes both the web terminal (port 8000) and SSH (port 22) through tunnels (cloudflared TCP quick tunnel auto-installed, with bore/localhost.run fallback). Open the printed web tunnel URL in a browser, or connect via the printed SSH endpoint as `root` (password: `tricky`). Serveo is no longer used.

## Why did mpv or other players fail with the old audio stream?
The old endpoint opened PulseAudio's `default` source for every browser and did not work with native PipeWire players. The new audio layer captures the default playback sink through `pw-record` instead, shares one encoder between all listeners, and only runs while a browser is listening. Force the driver with `TRICKY_AUDIO_BACKEND=pipewire`, or turn audio off with `TRICKY_AUDIO_BACKEND=off`. See the README for all `TRICKY_AUDIO_*` options.

## Why is it slow when typing commands?
The slowness is actually due to data delivery and HTTP requests; we are currently optimizing this.

This issue is more noticeable if you are located very far from the servers where your actions are running.

## Some kind of witchcraft to make this work?
Nope.

## Why are there commits without an explanation?
The thing is, I initially treated this repo as an experiment—nothing serious, And also "vibe-coding"—but now I’m treating it like a real repo.

## How vulnerable is this repository, and what is the possibility of it being deleted?
It’s quite vulnerable in the sense that it could potentially take down my repository—though I don’t think that’s likely, since it’s running in Docker, where everything is temporary.
That said, in the case of Codeberg, it can cause the platform to slow down if a lot of people are doing the same thing.
