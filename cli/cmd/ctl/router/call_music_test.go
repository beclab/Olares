package router

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func musicCommand(t *testing.T, line ...string) (*cobra.Command, *mediaFlags) {
	t.Helper()
	return mediaCommand(t, musicFields, line...)
}

func TestMusicGenerationRoutesAndBody(t *testing.T) {
	t.Setenv(dataPlaneURLEnv, "")
	direct := audioGenerationKind("music", "track", ".mp3", "")
	if direct.submitPath != "/v2/generations" || direct.get("gen_1") != "/v2/generations/gen_1" || direct.content("gen_1") != "/v2/generations/gen_1/content" {
		t.Fatalf("unexpected routes: %+v", direct)
	}
	const lyrics = "  [Verse]\n海风  随船\n[Chorus]\n回家  "
	serveAudioGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Method != "POST" || r.Header.Get("Idempotency-Key") != "song-1" || r.Header.Get("Prefer") != "respond-async" {
			t.Errorf("unexpected submission: %s %s", r.Method, r.URL.Path)
		}
		switch r.URL.Path {
		case "/llm/media-cli/v1/generations":
			want := map[string]any{
				"model": "default-music-generation", "operation": "generate", "prompt": "piano", "seed": float64(0),
				"negative_prompt": "noise", "provider_options": map[string]any{"steps": float64(8)},
				"music":  map[string]any{"title": "Rain", "lyrics": lyrics, "instrumental": false},
				"output": map[string]any{"format": "wav", "duration_seconds": float64(30)},
			}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("body = %#v", body)
			}
		case "/llm/media-cli/v1/music/generations":
			want := map[string]any{
				"model": "FlowStudio/ace-step", "prompt": "piano", "seed": float64(0),
				"negative_prompt": "noise", "provider_options": map[string]any{"steps": float64(8)},
				"title": "Rain", "lyrics": lyrics, "instrumental": false, "output_format": "wav", "duration_seconds": float64(30),
			}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("legacy body = %#v", body)
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"gen_1","media_type":"music","status":"queued"}`)
	})
	for _, model := range []string{"", "FlowStudio/ace-step"} {
		cmd := newCallMusicCommand(nil)
		if timeout, err := cmd.Flags().GetDuration("timeout"); err != nil || timeout != 15*time.Minute {
			t.Fatalf("timeout=%v err=%v", timeout, err)
		}
		args := []string{
			"--no-wait", "--idempotency-key", "song-1", "--title", "Rain", "--lyrics", lyrics,
			"--instrumental=false", "--format", "wav", "--duration", "30", "--seed", "0",
			"--negative", "noise", "--provider-option", "steps=8",
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, "--", "piano")
		if err := runVerb(t, cmd, args...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMusicVocalsRequireASeparateStylePrompt(t *testing.T) {
	const lyrics = "[Verse]\n海风  随船\n[Chorus]\n回家"
	serveAudioGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid prompt reached %s", r.URL.Path)
	})
	for _, args := range [][]string{
		{"--lyrics", lyrics},
		{"--lyrics", lyrics, "soft pop", lyrics},
	} {
		err := runVerb(t, newCallMusicCommand(nil), args...)
		if err == nil || !strings.Contains(err.Error(), "--lyrics") || !strings.Contains(err.Error(), "style") {
			t.Errorf("args %q: expected style prompt guidance, got %v", args, err)
		}
	}
}

func TestMusicRecoveryDoesNotSubmitWithBlankIdentifiers(t *testing.T) {
	for _, flag := range []string{"--id", "--idempotency-key"} {
		err := runVerb(t, newCallMusicCommand(nil), flag, "  ", "piano")
		if err == nil || !strings.Contains(err.Error(), flag) {
			t.Fatalf("%s: %v", flag, err)
		}
	}
}

func TestMusicMissingDefaultSuggestsCompatibleVersion(t *testing.T) {
	serveAudioGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"no_default_model","message":"empty category"}}`)
	})
	err := runVerb(t, newCallMusicCommand(nil), "piano")
	if err == nil || !strings.Contains(err.Error(), "ACE Music V1 Flash 0.3.10") {
		t.Fatalf("missing installation hint: %v", err)
	}
}

func TestMusicCancellationPending(t *testing.T) {
	serveAudioGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.URL.Path != "/llm/media-cli/v1/music/generations/gen_1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"gen_1","status":"in_progress"}`)
	})
	var out bytes.Buffer
	cmd := newCallMusicCancelCommand(nil)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"gen_1"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "pending") || !strings.Contains(out.String(), "--id gen_1 --no-wait -o json") || strings.Contains(out.String(), "billed") {
		t.Fatalf("unexpected reply: %s", out.String())
	}
}

// Same reason as the canonical builder: a field nobody asked for is a field
// the resolved model may have no parameter for, and sending it is asking.
func TestAMusicBodyCarriesOnlyWhatWasAskedFor(t *testing.T) {
	cmd, flags := musicCommand(t)
	body, err := musicBody(cmd, "FlowStudio/ace-step", "a waltz", flags)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	encoded, err := json.Marshal(body.legacyMusic())
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if string(encoded) != `{"model":"FlowStudio/ace-step","prompt":"a waltz"}` {
		t.Errorf("body carries more than was asked for: %s", encoded)
	}
}

// Repainting is the one operation music has besides generating from nothing,
// and it works on a recording. Each half without the other is a request that
// cannot mean anything.
func TestARepaintNeedsARecordingAndARecordingNeedsARepaint(t *testing.T) {
	cmd, flags := musicCommand(t, "--repaint", "--audio", "data:audio/mpeg;base64,AA==")
	body, err := musicBody(cmd, "FlowStudio/ace-step", "brighter chorus", flags)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if flat := body.legacyMusic(); flat.Operation != "repaint" || flat.InputAudio == "" {
		t.Errorf("body: %+v", flat)
	}

	cmd, flags = musicCommand(t, "--repaint")
	if _, err := musicBody(cmd, "FlowStudio/ace-step", "brighter", flags); err == nil ||
		!strings.Contains(err.Error(), "--audio") {
		t.Errorf("a repaint with nothing to repaint: %v", err)
	}

	cmd, flags = musicCommand(t, "--audio", "data:audio/mpeg;base64,AA==")
	if _, err := musicBody(cmd, "FlowStudio/ace-step", "a waltz", flags); err == nil ||
		!strings.Contains(err.Error(), "--repaint") {
		t.Errorf("a recording on a plain generate: %v", err)
	}
}

// A canceled generation is terminal. Treating it as unfinished would wait out
// the whole timeout for a state nothing is going to leave.
func TestACanceledTrackIsFinished(t *testing.T) {
	gen := &generationView{Status: "canceled"}
	if !gen.done() {
		t.Fatal("a canceled generation is not going to become anything else")
	}
	if gen.failed() {
		t.Fatal("cancelling is not failing; the difference is who asked")
	}
	if !gen.canceled() {
		t.Fatal("canceled should read as canceled")
	}
}

// Format and draft answer with a document rather than a file, and the text is
// the whole point, so it does not go in a table cell to be clipped.
func TestAFormatShowsBothVersionsAndWhatChanged(t *testing.T) {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(`{
	  "id": "mf_1", "object": "music.format", "status": "completed",
	  "model": "FlowStudio/ace-step", "vocal_language": "en",
	  "draft_prompt": "a waltz", "effective_prompt": "a slow waltz, 3/4, strings",
	  "draft_lyrics": "la la", "effective_lyrics": "[verse]\nla la la",
	  "warnings": ["lyrics were padded to fill 180 seconds"]
	}`), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var buf bytes.Buffer
	if err := renderMusicText(&buf, "format", raw); err != nil {
		t.Fatalf("renderMusicText: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"DRAFT PROMPT", "EFFECTIVE PROMPT", "EFFECTIVE LYRICS",
		"[verse]", "lyrics were padded", "Nothing was generated",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("should show %q, got:\n%s", want, out)
		}
	}
}

// A field this build has never heard of still reaches the reader, because the
// task is held as it arrived rather than decoded into a struct.
func TestAMusicTaskReadsItsLifecycleWithoutDecodingTheRest(t *testing.T) {
	task := musicTask{}
	if err := json.Unmarshal([]byte(
		`{"id":"md_1","status":"failed","error":"the model refused the brief","tempo_bpm":128}`,
	), &task.raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !task.done() || !task.failed() {
		t.Fatalf("a failed task is finished: %+v", task.raw)
	}
	if got := task.reason(); got != "the model refused the brief" {
		t.Fatalf("reason: %q", got)
	}
	if _, ok := task.raw["tempo_bpm"]; !ok {
		t.Fatal("a field this build does not know should survive to the JSON output")
	}
}

// An interrupted submit is the case this exists for, so two of them must not
// collide on one key.
func TestEachSubmitMintsItsOwnIdempotencyKey(t *testing.T) {
	first, err := idempotencyKey()
	if err != nil {
		t.Fatalf("idempotencyKey: %v", err)
	}
	second, err := idempotencyKey()
	if err != nil {
		t.Fatalf("idempotencyKey: %v", err)
	}
	if first == second {
		t.Fatal("two submits sharing a key would be answered with one track")
	}
	// Router accepts one printable-ASCII value of 1 to 255 bytes.
	if len(first) == 0 || len(first) > 255 {
		t.Fatalf("key is %d bytes: %q", len(first), first)
	}
	for i := 0; i < len(first); i++ {
		if first[i] < 0x21 || first[i] > 0x7e {
			t.Fatalf("key carries a byte Router refuses: %q", first)
		}
	}
}

// A lyric timeline is read in the order it is sung, and the position of a line
// is what a player seeks to. Seconds alone are too coarse to seek by, and a
// duration string reads as how long a line lasts rather than when it starts.
func TestALyricTimelineIsPrintedAsPositions(t *testing.T) {
	const raw = `{"segments":[
	  {"text":"the first line","start_seconds":0,"end_seconds":3.5},
	  {"text":"the second line","start_seconds":3.5,"end_seconds":7.25},
	  {"text":"the last line","start_seconds":124.5,"end_seconds":131}
	]}`
	var alignment musicAlignment
	if err := json.Unmarshal([]byte(raw), &alignment); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var buf bytes.Buffer
	if err := renderMusicAlignment(&buf, &alignment); err != nil {
		t.Fatalf("renderMusicAlignment: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"00:00.0  the first line", "00:03.5  the second line", "02:04.5  the last line"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	// The end of the last line bounds the timeline, and the ends are in the
	// json rather than in every row: a reader following words does not want
	// two timestamps per line.
	if !strings.Contains(out, "3 lines, through 02:11.0") {
		t.Errorf("the timeline was not bounded:\n%s", out)
	}
}

// A completed instrumental has no words to place and an older model
// application serves no timeline at all. Both are an empty answer, and
// printing nothing would read as a command that failed silently.
func TestATrackWithNoTimelineSaysSo(t *testing.T) {
	var buf bytes.Buffer
	if err := renderMusicAlignment(&buf, &musicAlignment{}); err != nil {
		t.Fatalf("renderMusicAlignment: %v", err)
	}
	if !strings.Contains(buf.String(), "no lyric timeline") {
		t.Errorf("an empty timeline said nothing:\n%s", buf.String())
	}
}

// The words to read and the words to sing are two fields on purpose. Dropping
// the second on the way through makes the first look like the whole answer.
func TestBothSpellingsOfTheLyricsSurviveAFormatPass(t *testing.T) {
	const raw = `{"id":"fmt_1","status":"succeeded","model":"FlowStudio/ace-step",
	"effective_lyrics":"we ride at dawn","conditioning_lyrics":"[verse] we ride at dawn [chorus]"}`
	var view musicFormatView
	if err := json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.ConditioningLyrics == "" {
		t.Fatalf("the model's own spelling was dropped: %+v", view)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	var buf bytes.Buffer
	if err := renderMusicText(&buf, "format", fields); err != nil {
		t.Fatalf("renderMusicText: %v", err)
	}
	for _, want := range []string{"EFFECTIVE LYRICS", "CONDITIONING LYRICS"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("expected %q in:\n%s", want, buf.String())
		}
	}
}
