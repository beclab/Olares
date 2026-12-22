---
outline: [2, 3]
description: Generate songs locally with ACE Music on Olares, make acoustic covers, edit musical scores, and export your tracks.
head:
  - - meta
    - name: keywords
      content: Olares, ACE Music, ACE Music V1 Flash, AI music, local music generation, acoustic covers, score editing
app_version: "0.3.6"
doc_version: "1.0"
doc_updated: "2026-12-18"
---

# Generate and customize music with ACE Music

ACE Music runs locally on Olares and uses ACE Music V1 Flash to turn a description and lyrics into a song. You can specify the instruments, vocal style, and mood, then start listening while the model is still generating the track.

In this example, you'll create a one-minute synth-pop song and use its score to make an acoustic folk cover. Both versions stay in your library on Olares so you can compare them and download your favorite.

## Learning objectives

By the end of this guide, you'll be able to:

- Install ACE Music and check when the model is ready.
- Generate a song with vocals and an editable score.
- Change the arrangement while keeping the melody and chords.
- Reuse a description to try a different melody.
- Edit a score, organize your songs, and export audio.

## Prerequisites

- Olares 1.12.8 or later.
- An amd64 (x86-64) device with an NVIDIA GPU and at least 23 GiB of available GPU memory.
- At least 2 CPU cores and 16 GiB of RAM.
- At least 1 GiB of available disk space for the app, plus 16.4 GB for model files.

## Install ACE Music

1. Open Market and search for "ACE Music".
2. Click **Get**, then **Install**, and wait for installation to complete.

3. Open ACE Music from Launchpad.
4. Keep the device online until the status at the top of the page changes to **Ready**.

:::info First launch
On first launch, Model Console downloads about 16.4 GB of model files. All users on the same Olares device share these files.
:::

## Explore the interface

![ACE Music with Compose on the left, Library in the center, Current song on the right, and the player at the bottom](/images/manual/use-cases/ace-music-interface.png#bordered)

- **Compose** is where you enter a description and lyrics, choose a reference song, and adjust generation settings.
- **Library** lists your songs and lets you upload audio.
- **Current song** shows the selected song's details, lyrics, and score. You can also make a cover or download the song here.
- Use the player at the bottom to pause playback, skip between songs, or jump to a different part of the track.

## Create your first song

Start with a bright, nostalgic synth-pop track. Give it a bouncy beat, a playful vocal, and a chorus that's easy to sing along to.

### Describe the sound

In **Compose**, use **Description** to tell the model what you want to hear. A few specific details help shape the result.

| Element | Examples |
|-|-|
| Genre | Synth-pop, indie folk, jazz |
| Vocals | Playful female vocals, warm male vocals |
| Instruments | Retro synthesizers, acoustic guitar, piano |
| Mood | Nostalgic, dreamy, energetic |
| Rhythm and tempo | Bouncy electronic drums, slow tempo |

Enter the following description:

```text
Bright, nostalgic synth-pop with bouncy electronic drums, a groovy synth bass, shimmering retro synthesizers, playful female vocals, and a catchy melodic chorus. Clean production with a light Y2K atmosphere.
```

### Add your lyrics

Paste the following text into **Lyrics**. Put each section tag on its own line. The tags mark the verse, chorus, and outro.

```text
[Verse]
Silver lights across the street
Every corner has a beat
Running through the evening glow
Anywhere we want to go

[Chorus]
When the lights go green
We're somewhere in between
All the things we used to know
And the places we could go

[Outro]
Let the city fade away
We can keep this little day
```

You can [adjust the description and section tags](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/PROMPTING.md) to guide the vocal delivery and song structure.

### Choose a generation mode and duration

The three modes below **Lyrics** determine what ACE Music generates.

| Mode | When to use it |
|-|-|
| **Audio** | You want to listen to a song without generating a score. |
| **Score + audio** | You want a recording and a score you can edit or use for a cover. |
| **Score** | You want to review or edit the score before generating audio. |

1. Select **Score + audio**. You'll use the score for the acoustic cover.
2. Turn on **Streaming** to listen as soon as the first part of the track is ready. With streaming off, playback starts only after the entire track is ready.
3. Expand **Advanced settings** and set the duration.

   | Setting | Value | Description |
   |-|-|-|
   | **Target length (s)** | `60` | The approximate duration you want, in seconds. |
   | **Maximum length (s)** | `90` | The upper limit for the track, in seconds. |

4. Leave the other settings at their defaults.

::: tip Leave room for the ending

Allow time for the intro, all the lyrics, and the outro. If the last line gets cut off, try increasing **Target length (s)**. Changing the target can also change the melody.

:::

### Generate and play the song

Click **Generate**. ACE Music first plans the tempo, key, meter, and duration. You can see these details in **Current song** as the model generates the score and audio.

With **Streaming** on, a message such as `59.2 s ready to play` tells you how much audio you can play so far. Use the player at the bottom to listen.

When the status in the upper-right corner changes to **Done**, the song is complete. ACE Music saves it in **Library**.

## Make an acoustic cover

Use the synth-pop track as a reference to keep its melody and chords while replacing the electronic arrangement with acoustic guitar, piano, and softer vocals.

### Set the reference song

1. Find the song you just created in **Library**.
2. Drag it to **Reference song** in **Compose**.
3. Check that **Lyrics** contains the original lyrics. ACE Music fills this field automatically if it's empty and the reference song has lyrics.

The song already has a score because you selected **Score + audio**. To inspect or edit the score first, select the track in **Library** and click **Make a cover** in **Current song**.

::: details Use an audio file from your computer

1. Click **Upload audio** in **Library** and select a file.
2. Select the uploaded track and click **Make a cover** in **Current song**. ACE Music uses [SheetSage2 to transcribe the melody and chords](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/COVER.md). This can take a while.
3. If the track doesn't already appear under **Reference song**, drag it there from **Library**.
4. Wait until you see **Its score is ready**. Enter a description for the new arrangement and add lyrics if you want vocals.

The SheetSage2 and MERT-v2-FullSong model weights are licensed for noncommercial use under [CC BY-NC 4.0](https://creativecommons.org/licenses/by-nc/4.0/).

:::

### Change the arrangement

Replace the text in **Description** with the following prompt. Keep the original lyrics.

```text
Warm acoustic indie folk with fingerpicked acoustic guitar, soft brushed drums, gentle piano, and intimate female vocals. A relaxed, nostalgic atmosphere with natural harmonies and a stripped-back acoustic arrangement.
```

### Generate the cover

1. Check that **Reference song** still shows the synth-pop track.
2. Click **Generate**.
3. When the cover is ready, switch between the two tracks in **Library**. Listen to the first line of the chorus in each version. Notice how the vocal melody carries over as the instruments and vocal delivery change.

## Try other ways to create music

### Start from a prompt example

ACE Music includes 200 examples. To start a new song, click **Remove** next to the reference track if it's still selected.

1. Click the book icon at the top of **Compose** to open the prompt library.
2. In **Examples**, filter by language or style.
3. Choose an example and click **Use**.
4. Edit the description and lyrics, then click **Generate**.

To save your own description and lyrics, click the bookmark icon in **Compose**. You can find saved prompts under **Mine**.

### Create an instrumental track

1. Make sure **Reference song** is empty.
2. Include `instrumental` in **Description** and describe the sound you want. For example:

   ```text
   A bright, playful instrumental synth-pop track with a nostalgic Y2K atmosphere. Bouncy electronic drums, groovy synth bass, sparkling retro synthesizers, and a catchy keyboard melody. Clean production with a gentle ending. No vocals or humming.
   ```

3. Leave **Lyrics** empty.
4. Select **Audio**, set the duration, and click **Generate**.

### Reuse a style with a new melody

Use **Reuse inputs** to try another melody with the same style description. To keep the original melody and chords, [make a cover](#make-an-acoustic-cover).

1. Select the original synth-pop song in **Library**.
2. Click **Reuse inputs** in **Current song** to restore the description, lyrics, and generation settings.
3. Make sure **Reference song** is empty. Keep **Description** and change **Lyrics** if you want new words.
4. In **Advanced settings**, set **Seed** to `-1` to use a random seed.
5. Click **Generate**.

To create several versions, use **−** and **+** next to **Generate** to choose how many songs to make. Larger batches can take longer.

## Edit the score

Select a song created with **Score + audio** or **Score** in **Library**. Expand **Score** in **Current song** to [view and edit the score](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/APP.md#the-score).

| View | What it shows |
|-|-|
| **Roll** | A piano roll showing the pitch and duration of each note. |
| **Staff** | The melody in standard musical notation. |
| **ABC** | An editable text version of the score in ABC notation. |

If you're familiar with ABC notation, try changing a few notes.

1. Select **ABC**.
2. Edit the notation and click **Apply changes**.
3. Click the play button below the score to hear the notes on their own.
4. Click **Generate audio** to create a new recording from the edited score.

## Play and manage your songs

### Listen to a song

Select a song in **Library**. Use the player at the bottom to play or pause the track, skip back 10 seconds, or switch to the previous or next song.

### Organize your library

Search **Library** by title, description, lyrics, or seed. Use workspaces to separate projects and playlists to group tracks.

To tell the two versions apart, click each title in **Current song** and add a label such as `Synth-pop` or `Acoustic`. Click **Change artwork** to replace the cover image.

### Download a song

1. Select the song in **Library**.
2. In **Current song**, choose a format next to **Download**.
3. Click **Download** to save the file to your computer.

| Format | Best for |
|-|-|
| FLAC | Keeping a lossless copy. |
| MP3 (320 kbps) | Sharing a smaller file for everyday listening. |
| WAV (24-bit) | Editing or mixing the track in audio software. |

## Learn more

- [ACE Music V1 Flash project](https://github.com/ACE-Music/ACE-Music-V1-Flash)
- [ACE Music app guide](https://github.com/ACE-Music/ACE-Music-V1-Flash/blob/main/docs/APP.md)
