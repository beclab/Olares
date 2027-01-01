# Calling a model — pictures, clips, tracks and meshes

> **Prerequisite:** [the calling contract](olares-router-calling.md) covers credentials, model names and errors. Only `3d` requires a model among the four generation commands below.
>
> **From inside an application, only through its proxy.** These four verbs are the ones whose result is filed under whoever asked, so a call that reaches Router as the application files the generation under the shared chart owner and the person who asked cannot find it. Inside an application that sets `OLARES_ROUTER_DATA_PLANE_URL` the verbs go through its proxy as the person; where it is not set, use the host application's own skill — see [inside an application](olares-router-calling.md#inside-an-application-the-host-says-who-is-calling).

```
olares-cli router call image "a red bicycle" --out bike.png
olares-cli router call image "make it blue" --model OpenAI/gpt-image-1 --operation edit --image bike.png --out blue.png
olares-cli router call video "a bicycle rolling downhill" --out clip.mp4
olares-cli router call music --instrumental --duration 30 --format mp3 --out waltz.mp3 -- "a slow waltz"
olares-cli router call music --instrumental=false --format wav --no-wait --idempotency-key song-1 -o json -- "帮我生成一首摇滚风格的歌曲"
olares-cli router call music --instrumental=false --no-wait --idempotency-key song-2 -o json --lyrics "$lyrics" -- "a soft piano ballad"
olares-cli router call music --id <generation-id> --out outputs/song.wav -o json
olares-cli router call music format "a slow waltz" --model FlowStudio/<workflow> --lyrics "…" --vocal-language en
olares-cli router call music draft "a defiant closing credits song" --model FlowStudio/<workflow>
olares-cli router call music alignment <generation-id>
olares-cli router call music cancel <generation-id>
olares-cli router call 3d --model FlowStudio/<workflow> --image lantern.png --out lantern.glb
```

## Work that outlives the request

Use `--out` for a file, `--no-wait` to get a receipt, `--id <id>` to collect later and `--output-id` to select an output. The wait defaults are five minutes for images, twenty for video and fifteen for music and 3D. A timeout stops local waiting and leaves the job running. For music, combine `--out` with `-o json` to save the track and print metadata. For other media, omit `-o json` when downloading the file.

The generation is anchored on `(user, key)`, so a `--no-wait` submission and the `--id` that collects it have to run under the same credential — see [the calling contract](olares-router-calling.md#the-identity-is-also-the-anchor).

## One contract, four shapes

Each verb offers only the fields its own family can express — an image has no `--fps`, a mesh has no `--lyrics` — so a field that could only be refused is not a flag there at all; all four share `--negative`, `--seed` and `--provider-option k=v`, the last carrying a vendor knob this contract has no field for. Some providers narrow it again per model rather than per family: where a row carries `canonical_fields` (`router call models --operations -o json`), that list is the whole vocabulary that model accepts, and a field outside it is refused as `media_field_*` before any provider sees it. A row without the key declares nothing and takes its family's full set — absent is not empty. For an edit, choose a row whose `creative.operations` includes `edit`; Router refuses a model that does not declare it before quota or an upstream billable call.

Leaving `--seed` off gives the run a fresh seed, so the same prompt asked twice returns two different results. Pass one only to reproduce a specific earlier result. `--size` and `--aspect-ratio` describe the same shape, so giving both is refused before the request. `3d` is the one family that needs no words at all: most 3D workflows work from a picture, so `--image lantern.png` is a complete request, and a local file becomes a data URL while a data URL or a link is sent as written.

Image and video retain their original request formats. Default music and 3D use the unified generation contract. Explicit legacy music providers and repaint retain their dedicated routes.

An explicit image operation is the exception. `call image --operation edit --image <file>` uses the unified generation route with canonical `inputs.images`; `--mask` adds `inputs.mask`. Router converts that request to a cloud provider's multipart `/images/edits` wire or forwards it to the selected FlowStudio workflow. Prompt-only image generation stays on `/images/generations` for compatibility. A no-wait edit is collected with the same `--operation edit --id <id>` so the command reads the unified generation route.

## Music

Use `router call music` without `--model` for `default-music-generation`. Native writing requires ACE Music V1 Flash 0.3.14 or later with the built-in 9B writer. If unavailable, report the problem and check `router model list --mode music_generation`.

- Treat a song request as vocal unless the user explicitly asks for instrumental music. For a new song without supplied lyrics, use `--instrumental=false` and copy the full request verbatim after `--` as one safely quoted argument. Preserve the theme, style and constraints. Default to the language of the request unless the user specifies another singing language. Keep that instruction in the original text. Never translate or shorten it to genre tags. For follow-ups, apply the requested changes to the original brief. Use `--duration` when specified. Leave lyrics and the arrangement description to ACE Music. Do not run format, draft, or a separate writing step.
- With supplied words, keep `--instrumental=false` and end with `--lyrics "$lyrics" -- "$style"`. Preserve the exact words, spaces and line breaks. Send only the style or other musical requirements in the prompt. ACE Music generates just the description.
- Use `--instrumental` alone for explicit instrumentals. Omitting both lyrics and the flag retains the instrumental default for existing callers. Never retry a failed vocal request as instrumental or write replacement lyrics.
- Save the exact request and a unique stable `idempotency_key` in the workspace before each new submission. Use `--no-wait --idempotency-key <key> -o json`, then immediately persist the returned `id` as `generation_id` alongside that key. After a timeout or interruption, resume with `router call music --id <id> --out <file> -o json` using the same identity. Save the audio and use the returned `effective_lyrics` and `effective_prompt` as the final lyrics and arrangement description. Only if there is no receipt, repeat the identical request on the same route with its original key.
- The CLI creates missing parent directories for `--out` and retries temporary lookup and download failures with the same track ID. If retries run out, resume with the same `--id` and `--out` after the service recovers. Never submit another song to recover an existing track.
- `music cancel <id>` requests cancellation. For `in_progress`, check `music --id <id> --no-wait -o json` until terminal. ACE Music records zero cost for canceled tracks. A track that finishes first can still be collected.

### Provider-specific tools

Use the following features only when supported by the selected provider.

`music format` previews a rewrite. `music draft` creates a caption and lyrics from a brief. Both require a compatible `--model` for submission. `music alignment <id>` reads a finished track’s lyric timeline and can return `lyrics_alignment_unavailable` when unsupported.

Both text passes return two lyric fields on purpose: `effective_lyrics` is what the song says, for a person to read, and `conditioning_lyrics` is the same words spelled for the model, with phoneme hints and section markers — a player shows one and the model sings the other. `music` itself also takes `--title`, and `--repaint` with `--audio` regenerates part of a recording you already have. A prompt whose first word is `format`, `draft`, `alignment` or `cancel` needs quoting.
