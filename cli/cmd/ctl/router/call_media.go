package router

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/beclab/Olares/cli/pkg/cmdutil"
)

// The media create routes, and the two routes each of them leaves behind:
// GET …/{id} and GET …/{id}/content.
//
// Both unified and provider-specific routes create asynchronous generations.
// They write the same record and answer with the same shape, so everything past
// the submission is shared — the wait, the download, the file name. Which route
// a verb uses, and why, is in call_media_canonical.go.
//
// These are the only calls in this tree that outlive the request that made them.
// An image takes seconds and a video takes minutes, so Router records the work
// as a generation, hands back its id, and answers questions about it afterwards.
// The bytes are never in that record — a video in a JSON field is a video nobody
// can stream — so the file comes from the /content route.
//
// Both verbs therefore have the same shape: submit, wait, write the file. And
// both take --no-wait, which prints the id and stops, and --id, which picks a
// generation up later. A generation expires; --id after that is a 404 rather
// than a file, which is why --no-wait says when.
//
// Images have one wrinkle worth stating. Router serves image generation two
// ways: synchronously, forwarding the provider's answer as it arrives, and
// asynchronously, persisting a generation. This verb asks for the second, since
// that is what gives a file to write and an id to come back for — and falls back
// to the first on a Router with no persistent media API, where the bytes arrive
// inline instead. Video has only the asynchronous path.
//
// An image edit uses Router's canonical /v1/generations surface. That surface
// turns data-URL inputs into the multipart upload a cloud provider needs, while
// handing the same canonical request to a FlowStudio edit workflow.

// generationView is Router's record of one piece of work, and every media
// family answers with it on all three routes.
//
// What a generation produced is stated in outputs rather than left inside the
// provider's own JSON, and progress and usage are Router's fields rather than
// the vendor's. provider_response is whatever the upstream said that Router has
// no field for: a whitelist, optional, and not needed to use a generation.
type generationView struct {
	ID        string             `json:"id"`
	Object    string             `json:"object"`
	MediaType string             `json:"media_type"`
	Operation string             `json:"operation"`
	Status    string             `json:"status"`
	Progress  *float64           `json:"progress,omitempty"`
	Model     string             `json:"model"`
	Outputs   []generationOutput `json:"outputs,omitempty"`
	Usage     *generationUsage   `json:"usage,omitempty"`
	Response  json.RawMessage    `json:"provider_response,omitempty"`
	ErrorCode *string            `json:"error_code,omitempty"`
	Error     *string            `json:"error,omitempty"`
	CreatedAt time.Time          `json:"created_at"`
	ExpiresAt time.Time          `json:"expires_at"`

	EffectivePrompt string `json:"effective_prompt,omitempty"`
	EffectiveLyrics string `json:"effective_lyrics,omitempty"`
}

// generationOutput is one artifact. A zero measurement means the provider did
// not report it, never that it is zero, and content_url addresses this Router
// rather than anything upstream.
type generationOutput struct {
	ID              string  `json:"id"`
	ContentType     string  `json:"content_type,omitempty"`
	Width           int     `json:"width,omitempty"`
	Height          int     `json:"height,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	ContentURL      string  `json:"content_url"`
}

// generationUsage is what the provider said it produced, and it is absent
// unless the provider said something.
type generationUsage struct {
	Count   int     `json:"count,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
}

func (g *generationView) done() bool {
	switch strings.ToLower(g.Status) {
	case "completed", "failed", "canceled":
		return true
	}
	return false
}

func (g *generationView) failed() bool { return strings.EqualFold(g.Status, "failed") }

// canceled is terminal without being a failure. Only a track can reach it, and
// only because somebody asked: waiting for one would be waiting for a state
// nothing will leave.
func (g *generationView) canceled() bool { return strings.EqualFold(g.Status, "canceled") }

// progressNote is the one thing worth showing while waiting. Not every provider
// reports it, and its absence is not worth a word.
func (g *generationView) progressNote() string {
	if g.Progress == nil {
		return ""
	}
	return fmt.Sprintf(", %.0f%%", *g.Progress)
}

// outputIDs are the pieces this generation produced, named. Asking for a named
// output is how a caller avoids depending on which one happens to be first —
// and a provider that settled without naming anything is reported as one
// unnamed output, which is nothing to choose between and so nothing to list.
func (g *generationView) outputIDs() []string {
	out := make([]string, 0, len(g.Outputs))
	for _, o := range g.Outputs {
		if s := strings.TrimSpace(o.ID); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (g *generationView) reason() string {
	switch {
	case g.Error != nil && strings.TrimSpace(*g.Error) != "":
		return *g.Error
	case g.ErrorCode != nil && strings.TrimSpace(*g.ErrorCode) != "":
		return *g.ErrorCode
	}
	return "the provider did not say why"
}

type mediaOptions struct {
	Out      string
	OutputID string
	Wait     bool
	Timeout  time.Duration
	APIKey   string
	OutputIn string
	ID       string
	// Body is the request, built by the verb. Which shape it is follows from
	// the route: the released routes take their own flat keys, and
	// /v1/generations takes the canonical body. Neither is assembled here,
	// because a verb knows which fields its family admits and this does not.
	Body any
	// Idempotent asks for a key on the submit. Music and speech generation
	// honor it, so a client can recover a lost receipt by reusing the key.
	Idempotent     bool
	IdempotencyKey string
}

func newCallImageCommand(f *cmdutil.Factory) *cobra.Command {
	var (
		output   string
		model    string
		out      string
		outputID string
		noWait   bool
		id       string
		timeout  time.Duration
		apiKey   string
		flags    mediaFlags
	)
	cmd := &cobra.Command{
		Use:   "image [prompt…]",
		Short: "generate or edit an image",
		Long: `Generate an image from a description, or edit an existing image.

The image is written to --out, or to a file named after the generation in the
current directory. What comes back is a file rather than a URL: Router holds the
bytes, so the picture does not depend on a provider's link staying alive.

--size asks for pixels and --aspect-ratio for a shape; they describe the same
thing two ways, so give one. Values are checked against the resolved model's own
parameters before anything is billed, and a field it has no parameter for is
refused rather than dropped.

--no-wait prints the generation id and stops; "--id <id>" collects it later, and
also reports one that is still running. A generation expires, and --no-wait says
when: after that the id is gone along with the image.

Image generation needs a model whose mode is image_generation; "olares-cli router
list --mode image_generation" shows the ones that qualify.

Image editing uses --operation edit with one or more --image inputs and an
optional --mask. It runs through Router's canonical generation lifecycle, so
the same command works with a FlowStudio edit workflow and a cloud model whose
catalog declares the edit operation. When collecting a no-wait edit later,
repeat --operation edit with --id so the canonical generation route is used.

Examples:
  olares-cli router call image "a red bicycle in the rain"
  olares-cli router call image "a logo for a coffee shop" --out logo.png
  olares-cli router call image "a wide landscape" --size 1792x1024
  olares-cli router call image "a portrait" --aspect-ratio 2:3 --quality high --seed 7
  olares-cli router call image "make the bicycle blue" --model OpenAI/gpt-image-1 --operation edit --image bike.png --out blue.png
  olares-cli router call image "slow one" --no-wait
  olares-cli router call image --id gen_01H…
`,
		Args: cobra.ArbitraryArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return runImageMedia(c, f, legacyVerb{
				model: callModel(model, categoryImage), id: id, out: out, outputID: outputID,
				wait: !noWait, timeout: timeout, apiKey: apiKey, format: output,
				flags: &flags, args: args,
			})
		},
	}
	cmd.Flags().StringVar(&model, "model", "", modelFlagHelp(categoryImage))
	cmd.Flags().StringVar(&out, "out", "", "write the image here instead of a name derived from the generation")
	cmd.Flags().StringVar(&outputID, "output-id", "", "which of the generation's outputs to write; the first when omitted")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "print the generation id instead of waiting for the image")
	cmd.Flags().StringVar(&id, "id", "", "collect a generation submitted earlier")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "give up waiting after this long; the work continues")
	cmd.Flags().StringVar(&apiKey, "api-key", "", dataPlaneKeyFlagUsage)
	flags.register(cmd, imageFields...)
	addOutputFlag(cmd, &output)
	return cmd
}

func newCallVideoCommand(f *cmdutil.Factory) *cobra.Command {
	var (
		output   string
		model    string
		out      string
		outputID string
		noWait   bool
		id       string
		timeout  time.Duration
		apiKey   string
		flags    mediaFlags
	)
	cmd := &cobra.Command{
		Use:   "video [prompt…]",
		Short: "generate a video",
		Long: `Generate a video from a description.

Video generation is always asynchronous — minutes, not seconds — so this submits
the work and then waits, writing the file to --out or to a name derived from the
generation. --no-wait prints the id instead, and "--id <id>" collects it later.

Waiting costs nothing and stopping the wait cancels nothing: the work continues
at the provider either way, and it is billed either way. The generation expires,
and the id stops working when it does.

--operation asks for something other than generating from text: edit, extend,
lip_sync, first_last_frame and the rest. Which inputs an operation reads follows
from the operation — a lip sync needs --audio, an extend needs
--source-generation — and a model that does not declare the one you named is
refused before anything is billed.

--size and --aspect-ratio and --resolution overlap: give --size or one of the
other two, not both.

Video generation needs a model whose mode is video_generation; "olares-cli router
list --mode video_generation" shows the ones that qualify.

Examples:
  olares-cli router call video "a paper plane over a city at dusk"
  olares-cli router call video "waves on a beach" --out waves.mp4 --timeout 20m
  olares-cli router call video "a slow pan" --resolution 1080p --duration 8 --fps 24
  olares-cli router call video --operation lip_sync --image face.png --audio line.wav
  olares-cli router call video "long one" --no-wait
  olares-cli router call video --id gen_01H…
`,
		Args: cobra.ArbitraryArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return runLegacyMedia(c, f, videoKind, legacyVerb{
				model: callModel(model, categoryVideo), id: id, out: out, outputID: outputID,
				wait: !noWait, timeout: timeout, apiKey: apiKey, format: output,
				flags: &flags, args: args,
				// An operation names what to do with the inputs, and several of
				// them describe the whole request: extending a clip or syncing
				// a mouth to a recording needs no words.
				inputHint: "name what to work from with --" + flagImage +
					", --" + flagAudioIn + " or --" + flagSource,
			})
		},
	}
	cmd.Flags().StringVar(&model, "model", "", modelFlagHelp(categoryVideo))
	cmd.Flags().StringVar(&out, "out", "", "write the video here instead of a name derived from the generation")
	cmd.Flags().StringVar(&outputID, "output-id", "", "which of the generation's outputs to write; the first when omitted")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "print the generation id instead of waiting for the video")
	cmd.Flags().StringVar(&id, "id", "", "collect a generation submitted earlier")
	cmd.Flags().DurationVar(&timeout, "timeout", 20*time.Minute, "give up waiting after this long; the work continues")
	cmd.Flags().StringVar(&apiKey, "api-key", "", dataPlaneKeyFlagUsage)
	flags.register(cmd, videoFields...)
	addOutputFlag(cmd, &output)
	return cmd
}

// legacyVerb is what image and video differ in, which past the field list is
// only how long a caller is expected to wait.
type legacyVerb struct {
	model     string
	id        string
	out       string
	outputID  string
	wait      bool
	timeout   time.Duration
	apiKey    string
	format    string
	flags     *mediaFlags
	args      []string
	inputHint string
}

// runLegacyMedia submits on the route the family was released on.
//
// The body is the released spelling rather than the canonical one, and that is
// not a compatibility shim: Router lifts every one of those keys onto the
// canonical field it means before anything is gated or billed, so the same
// request is described either way. What the released image route has that the
// unified one cannot is a synchronous answer for a provider that keeps no
// generations, and moving off it would refuse the most widely installed
// provider there is.
func runLegacyMedia(
	c *cobra.Command, f *cmdutil.Factory, kind mediaKind, verb legacyVerb,
) error {
	opts := mediaOptions{
		Out: verb.out, OutputID: verb.outputID, Wait: verb.wait, Timeout: verb.timeout,
		APIKey: verb.apiKey, OutputIn: verb.format, ID: strings.TrimSpace(verb.id),
	}
	if opts.ID != "" {
		if len(verb.args) > 0 {
			return fmt.Errorf("--id collects a generation that already exists; it takes no prompt")
		}
		return runMedia(c.Context(), f, kind, opts)
	}
	prompt, err := resolvePrompt(c, verb.flags, verb.args, verb.inputHint)
	if err != nil {
		return err
	}
	body, err := verb.flags.legacyBody(c, verb.model, prompt)
	if err != nil {
		return err
	}
	opts.Body = body
	return runMedia(c.Context(), f, kind, opts)
}

// mediaKind describes a generation family and its create, poll and content routes.
type mediaKind struct {
	mediaType  string // When set, --id must match this generation family.
	noun       string
	verb       string
	submitPath string
	get        func(id string) string
	content    func(id string) string
	defaultExt string
}

var imageKind = mediaKind{
	noun: "image", verb: "image", submitPath: epImageGenerations,
	get: epImageGeneration, content: epImageGenerationContent, defaultExt: ".png",
}

var imageOperationKind = mediaKind{
	noun: "image", verb: "image edit", submitPath: epGenerations,
	get: epGeneration, content: epGenerationContent, defaultExt: ".png",
}

var videoKind = mediaKind{
	noun: "video", verb: "video", submitPath: epVideos,
	get: epVideo, content: epVideoContent, defaultExt: ".mp4",
}

// The host proxy exposes its unified endpoint under /v1 and forwards it to V2.
func audioGenerationKind(mediaType, noun, ext, apiKey string) mediaKind {
	base := "/v2/generations"
	if resolveDataPlaneAuth(apiKey).Mode == authHost {
		base = epGenerations
	}
	return mediaKind{
		mediaType: mediaType, noun: noun, verb: mediaType, submitPath: base, defaultExt: ext,
		get:     func(id string) string { return base + "/" + url.PathEscape(id) },
		content: func(id string) string { return base + "/" + url.PathEscape(id) + "/content" },
	}
}

var (
	legacyMusicKind = mediaKind{
		mediaType: "music",
		noun:      "track", verb: "music", submitPath: epMusicGenerations,
		get: epMusicGeneration, content: epMusicGenerationContent, defaultExt: ".mp3",
	}
	model3DKind = mediaKind{
		noun: "model", verb: "3d", submitPath: epGenerations,
		get: epGeneration, content: epGenerationContent, defaultExt: ".glb",
	}
)

func runCallImage(ctx context.Context, f *cmdutil.Factory, opts mediaOptions) error {
	return runMedia(ctx, f, imageKind, opts)
}

// runImageMedia keeps prompt-only generation on the released image route and
// moves explicit image operations onto the canonical lifecycle. The latter is
// what can express inputs and lets Router select either FlowStudio's workflow
// adapter or a cloud provider's multipart edit endpoint.
func runImageMedia(c *cobra.Command, f *cmdutil.Factory, verb legacyVerb) error {
	operation := strings.TrimSpace(verb.flags.operation)
	canonical := operation != "" && operation != "generate"
	hasImage := c.Flags().Changed(flagImage) || c.Flags().Changed(flagMask)
	if hasImage && !canonical {
		return fmt.Errorf("--image and --mask require --operation edit (or another declared image operation)")
	}
	if !canonical {
		return runLegacyMedia(c, f, imageKind, verb)
	}
	opts := mediaOptions{
		Out: verb.out, OutputID: verb.outputID, Wait: verb.wait, Timeout: verb.timeout,
		APIKey: verb.apiKey, OutputIn: verb.format, ID: strings.TrimSpace(verb.id),
	}
	if opts.ID != "" {
		if len(verb.args) > 0 {
			return fmt.Errorf("--id collects a generation that already exists; it takes no prompt")
		}
		return runMedia(c.Context(), f, imageOperationKind, opts)
	}
	prompt, err := resolvePrompt(c, verb.flags, verb.args,
		"give --image for the picture to edit")
	if err != nil {
		return err
	}
	body, err := verb.flags.canonical(c, verb.model, prompt)
	if err != nil {
		return err
	}
	opts.Body = body
	return runMedia(c.Context(), f, imageOperationKind, opts)
}

func runCallVideo(ctx context.Context, f *cmdutil.Factory, opts mediaOptions) error {
	return runMedia(ctx, f, videoKind, opts)
}

// Content exports can take minutes to start, then stream hundreds of MiB.
// The polling timeout applies only to waitForGeneration.
func mediaClient(ctx context.Context, f *cmdutil.Factory, apiKey string) (*routerClient, error) {
	if auth := resolveDataPlaneAuth(apiKey); auth.Mode == authHost {
		return newRouterClient(&http.Client{}, auth.Base, ""), nil
	}
	pc, err := prepareLongRequest(ctx, f)
	if err != nil {
		return nil, err
	}
	return dataPlane(pc, apiKey), nil
}

func runMedia(ctx context.Context, f *cmdutil.Factory, kind mediaKind, opts mediaOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	format, err := parseFormat(opts.OutputIn)
	if err != nil {
		return err
	}
	dp, err := mediaClient(ctx, f, opts.APIKey)
	if err != nil {
		return err
	}

	var gen generationView
	if opts.ID == "" {
		inline, err := submitMedia(ctx, dp, kind, opts, &gen)
		if err != nil {
			return err
		}
		if inline != nil {
			// A Router with no persistent media API answered with the picture
			// itself. There is no id to come back for, so --no-wait has nothing
			// to hand over and the only thing left is to write the file.
			return writeInlineImage(inline, kind, opts, format)
		}
		if kind.mediaType == "music" && (gen.done() || gen.MediaType != "") && gen.MediaType != kind.mediaType {
			return fmt.Errorf("generation %s has media type %q. Expected music", gen.ID, gen.MediaType)
		}
		if !opts.Wait {
			if format == FormatJSON {
				return printJSON(os.Stdout, gen)
			}
			fmt.Printf("submitted as %s\n", gen.ID)
			fmt.Printf("`olares-cli router call %s --id %s` collects it; it expires %s\n",
				kind.verb, gen.ID, gen.ExpiresAt.Local().Format(time.RFC1123))
			return nil
		}
	}

	if !gen.done() {
		if err := waitForGeneration(ctx, dp, kind, &gen, opts, format == FormatTable); err != nil {
			return err
		}
	}
	if gen.failed() {
		return fmt.Errorf("%s %s failed: %s", kind.noun, gen.ID, gen.reason())
	}
	if gen.canceled() {
		if format == FormatJSON {
			return printJSON(os.Stdout, gen)
		}
		_, err := fmt.Printf("%s was canceled, so there is no %s to collect.\n", gen.ID, kind.noun)
		return err
	}
	if !gen.done() {
		if format == FormatJSON {
			return printJSON(os.Stdout, gen)
		}
		_, err := fmt.Printf("%s is %s%s; `olares-cli router call %s --id %s` collects it\n",
			gen.ID, nonEmpty(gen.Status), gen.progressNote(), kind.verb, gen.ID)
		return err
	}
	// An explicit music destination collects the track and its final lyrics
	// in one poll. JSON alone remains a metadata-only lookup.
	if format == FormatJSON && (kind.verb != "music" || strings.TrimSpace(opts.Out) == "") {
		return printJSON(os.Stdout, gen)
	}
	err = fetchGenerationContent(ctx, dp, kind, &gen, opts, format)
	if err != nil && kind.mediaType == "music" {
		return musicPickupError(err, gen.ID, opts, format)
	}
	return err
}

// submitMedia posts the request. A non-nil first result is the picture arriving
// inline, which only happens for an image on a Router that keeps no generations.
func submitMedia(ctx context.Context, dp *routerClient, kind mediaKind, opts mediaOptions, gen *generationView) ([]byte, error) {
	// Router persists a generation only when the caller asks it to. For video
	// the header is redundant and harmless; for an image it is the difference
	// between a record to come back to and a one-shot answer.
	async := dp.withHeader("Prefer", "respond-async")
	var key string
	if opts.Idempotent {
		key = opts.IdempotencyKey
		if key == "" {
			var err error
			key, err = idempotencyKey()
			if err != nil {
				return nil, err
			}
		}
		async = async.withHeader("Idempotency-Key", key)
	}
	status, err := async.doJSONWithStatus(ctx, "POST", kind.submitPath, opts.Body, gen)
	if opts.Idempotent {
		if err == nil && strings.TrimSpace(gen.ID) == "" {
			err = errors.New("generation response has no ID")
		}
		var uncertain *WriteUncertainError
		switch {
		case errors.As(err, &uncertain):
			uncertain.IdempotencyKey = key
		// Either hop can lose the reply after the job was accepted.
		case err != nil && status/100 == 2, lostGenerationReceipt(routerErrorOf(err)):
			return nil, &WriteUncertainError{Method: "POST", Path: kind.submitPath, Err: err, IdempotencyKey: key}
		}
	}
	if err == nil {
		return nil, nil
	}
	var re *RouterError
	if kind.noun == "image" && errors.As(err, &re) && re.Code == "image_generation_async_reserved" {
		var sync imageSyncResponse
		if serr := dp.doJSON(ctx, "POST", kind.submitPath, opts.Body, &sync); serr != nil {
			return nil, callErr(serr)
		}
		raw, derr := sync.bytes()
		if derr != nil {
			return nil, derr
		}
		return raw, nil
	}
	return nil, callErr(err)
}

func lostGenerationReceipt(re *RouterError) bool {
	if re == nil {
		return false
	}
	switch re.Status {
	case http.StatusBadGateway:
		return re.Type == "upstream_unreachable" || (re.Type == "upstream_error" && re.Code == "upstream_bad_gateway")
	case http.StatusGatewayTimeout:
		return re.Type == "upstream_error" && re.Code == "upstream_timeout"
	}
	return false
}

// imageSyncResponse is the OpenAI Images answer, which Router forwards as it
// arrives when it is not persisting a generation.
type imageSyncResponse struct {
	Data []struct {
		B64JSON string `json:"b64_json"`
		URL     string `json:"url"`
	} `json:"data"`
}

func (r *imageSyncResponse) bytes() ([]byte, error) {
	if len(r.Data) == 0 {
		return nil, fmt.Errorf("the provider returned no image")
	}
	first := r.Data[0]
	if s := strings.TrimSpace(first.B64JSON); s != "" {
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("decode the image the provider sent: %w", err)
		}
		return raw, nil
	}
	if s := strings.TrimSpace(first.URL); s != "" {
		return nil, fmt.Errorf("this Router keeps no generations, and the provider answered with a link "+
			"rather than the image: %s\nThe link is the provider's and usually expires; download it "+
			"before it does", s)
	}
	return nil, fmt.Errorf("the provider's answer carried neither an image nor a link to one")
}

func writeInlineImage(raw []byte, kind mediaKind, opts mediaOptions, format Format) error {
	path := strings.TrimSpace(opts.Out)
	if path == "" {
		path = "image-" + time.Now().Format("20060102-150405") + kind.defaultExt
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if format == FormatJSON {
		return printJSON(os.Stdout, map[string]any{"path": path, "bytes": len(raw)})
	}
	_, err := fmt.Printf("wrote %s (%s)\nThis Router keeps no generations, so there is no id to come back for.\n",
		path, humanBytes(int64(len(raw))))
	return err
}

// Only retry reads of an existing track. Replaying a submission could create
// a second song, even when the first request appeared to fail.
func (kind mediaKind) readGeneration(ctx context.Context, id string, get func() error) error {
	err := kind.retryRead(ctx, get)
	if err != nil && kind.mediaType == "music" && ctx.Err() == nil && transientGenerationError(err) {
		return fmt.Errorf("could not collect the track. Resume with `olares-cli router call music --id %s` and the original output options: %w", id, err)
	}
	return err
}

func (kind mediaKind) retryRead(ctx context.Context, get func() error) error {
	// Back off for 1, 2, 4, 8 and 16 seconds. A longer Retry-After must
	// fit in the same wait budget.
	budget := 31 * time.Second
	for backoff := time.Second; ; backoff *= 2 {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := get()
		if err == nil || kind.mediaType != "music" || !transientGenerationError(err) {
			return callErr(err)
		}
		delay := backoff
		if re := routerErrorOf(err); re != nil {
			delay = max(delay, re.RetryAfter)
		}
		if delay > budget {
			return callErr(err)
		}
		budget -= delay
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func transientGenerationError(err error) bool {
	if re := routerErrorOf(err); re != nil {
		switch re.Status {
		case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusBadGateway,
			http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		case http.StatusInternalServerError:
			return re.Code == "auth_lookup_failed" || re.RetryAfter > 0
		}
		return false
	}
	var networkError net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
		(errors.As(err, &networkError) && networkError.Timeout())
}

func waitForGeneration(ctx context.Context, dp *routerClient, kind mediaKind, gen *generationView,
	opts mediaOptions, verbose bool) error {
	waitCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	// The first lookup and subsequent polls share a deadline. Downloads use ctx.
	lookup := func(id string) error {
		return kind.readGeneration(waitCtx, id, func() error {
			var next generationView
			if err := dp.doJSON(waitCtx, "GET", kind.get(id), nil, &next); err != nil {
				return err
			}
			if kind.mediaType == "music" && next.ID != id {
				return fmt.Errorf("expected track %s, got generation %q", id, next.ID)
			}
			if kind.mediaType != "" && next.MediaType != kind.mediaType {
				return fmt.Errorf("generation %s has media type %q. %s --id requires a %s generation", id, next.MediaType, kind.verb, kind.mediaType)
			}
			*gen = next
			return nil
		})
	}
	if opts.ID != "" {
		if err := lookup(opts.ID); err != nil {
			if waitCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
				return fmt.Errorf("timed out checking %s --id %s. Retry with the same ID: %w",
					kind.verb, opts.ID, context.DeadlineExceeded)
			}
			return err
		}
		if !opts.Wait || gen.done() {
			return nil
		}
	}
	last := ""
	for waitCtx.Err() == nil {
		if verbose {
			note := gen.ID + ": " + nonEmpty(gen.Status) + gen.progressNote()
			if note != last {
				fmt.Fprintln(os.Stderr, note)
				last = note
			}
		}
		select {
		case <-waitCtx.Done():
			continue
		case <-time.After(2 * time.Second):
		}
		err := lookup(gen.ID)
		if waitCtx.Err() != nil {
			break
		}
		if err != nil {
			return err
		}
		if gen.done() {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%s %s is still %s after %s. The provider keeps working on it. "+
		"Use `olares-cli router call %s --id %s` to collect it: %w",
		kind.noun, gen.ID, nonEmpty(gen.Status), opts.Timeout, kind.verb, gen.ID, context.DeadlineExceeded)
}

func fetchGenerationContent(ctx context.Context, dp *routerClient, kind mediaKind,
	gen *generationView, opts mediaOptions, format Format) error {
	path := kind.content(gen.ID)
	if id := strings.TrimSpace(opts.OutputID); id != "" {
		param := "outputId"
		// The host proxy translates even the dedicated music route to V2.
		if kind.submitPath == epMusicGenerations && resolveDataPlaneAuth(opts.APIKey).Mode != authHost {
			param = "output_id"
		}
		path = withQuery(path, url.Values{param: {id}})
	}
	openContent := func(client *routerClient) (*http.Response, error) {
		var resp *http.Response
		err := kind.retryRead(ctx, func() error {
			r, err := client.do(ctx, "GET", path, nil, "")
			if err != nil {
				return err
			}
			if r.StatusCode/100 != 2 {
				defer r.Body.Close()
				raw, _ := io.ReadAll(r.Body)
				return withRetryAfter(client.formatErr("GET", path, r.StatusCode, raw), r.Header)
			}
			resp = r
			return nil
		})
		return resp, err
	}
	resp, err := openContent(dp)
	if err != nil {
		return err
	}

	target := strings.TrimSpace(opts.Out)
	if target == "" {
		target = gen.ID + extForContentType(resp.Header.Get("Content-Type"), kind.defaultExt)
	} else if kind.mediaType == "music" {
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			_ = resp.Body.Close()
			return fmt.Errorf("create download directory for %s: %w", target, err)
		}
	}
	written, err := kind.saveGenerationContent(target, resp, func(offset int64) (*http.Response, error) {
		return openContent(dp.withHeader("Range", fmt.Sprintf("bytes=%d-", offset)))
	})
	if err != nil {
		return err
	}
	if format == FormatJSON {
		return printJSON(os.Stdout, gen)
	}
	if _, err := fmt.Printf("wrote %s (%s)\n", target, humanBytes(written)); err != nil {
		return err
	}
	if others := gen.outputIDs(); len(others) > 1 {
		_, err := fmt.Fprintf(os.Stderr, "this generation has %d outputs (%s); --output-id names one\n",
			len(others), strings.Join(others, " "))
		return err
	}
	return nil
}

// saveGenerationContent keeps an incomplete transfer away from the requested
// path. A short read is resumed when the content endpoint supports Range; a
// server that ignores Range restarts the same temporary file from byte zero.
// Only a byte-complete payload is atomically renamed into place.
func (kind mediaKind) saveGenerationContent(target string, first *http.Response, resume func(int64) (*http.Response, error)) (int64, error) {
	if kind.mediaType == "music" && (first.StatusCode != http.StatusOK || first.Header.Get("Content-Range") != "") {
		_ = first.Body.Close()
		return 0, fmt.Errorf("expected a full track, got HTTP %d", first.StatusCode)
	}
	directory := filepath.Dir(target)
	temporary, err := os.CreateTemp(directory, "."+filepath.Base(target)+"-*.partial")
	if err != nil {
		_ = first.Body.Close()
		return 0, fmt.Errorf("create temporary download for %s: %w", target, err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = first.Body.Close()
		_ = temporary.Close()
		return 0, fmt.Errorf("secure temporary download for %s: %w", target, err)
	}

	response := first
	expected := response.ContentLength
	contentType := response.Header.Get("Content-Type")
	written := int64(0)
	for attempt := 0; attempt < 3; attempt++ {
		if kind.mediaType == "music" {
			mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
			if mediaType != "" && mediaType != "application/octet-stream" && !strings.HasPrefix(mediaType, "audio/") {
				_ = response.Body.Close()
				_ = temporary.Close()
				return 0, fmt.Errorf("expected audio, got %q", mediaType)
			}
		}
		copied, copyErr := io.Copy(temporary, response.Body)
		closeErr := response.Body.Close()
		written += copied
		complete := copyErr == nil && (expected < 0 || written == expected)
		if complete {
			if closeErr != nil {
				_ = temporary.Close()
				return 0, fmt.Errorf("close response for %s: %w", target, closeErr)
			}
			break
		}
		if written > expected && expected >= 0 {
			_ = temporary.Close()
			return 0, fmt.Errorf("download %s exceeded Content-Length: got %d bytes, expected %d", target, written, expected)
		}
		if attempt == 2 || resume == nil {
			_ = temporary.Close()
			if copyErr != nil {
				return 0, fmt.Errorf("write %s: %w", target, copyErr)
			}
			return 0, fmt.Errorf("download %s was truncated: got %d bytes, expected %d", target, written, expected)
		}

		next, resumeErr := resume(written)
		if resumeErr != nil {
			_ = temporary.Close()
			return 0, fmt.Errorf("resume %s at byte %d: %w", target, written, resumeErr)
		}
		response = next
		switch response.StatusCode {
		case http.StatusPartialContent:
			start, end, total, ok := parseContentRange(response.Header.Get("Content-Range"))
			inconsistent := (expected >= 0 && total != expected) ||
				(response.ContentLength >= 0 && response.ContentLength != end-start+1)
			if !ok || start != written || (kind.mediaType == "music" && inconsistent) {
				_ = response.Body.Close()
				_ = temporary.Close()
				return 0, fmt.Errorf("resume %s returned an invalid Content-Range", target)
			}
			expected = total
		case http.StatusOK:
			if kind.mediaType == "music" && (response.Header.Get("Content-Range") != "" ||
				(expected >= 0 && response.ContentLength >= 0 && expected != response.ContentLength)) {
				_ = response.Body.Close()
				_ = temporary.Close()
				return 0, fmt.Errorf("restarted track %s has an inconsistent length or range", target)
			}
			if err := temporary.Truncate(0); err != nil {
				_ = response.Body.Close()
				_ = temporary.Close()
				return 0, fmt.Errorf("restart download %s: %w", target, err)
			}
			if _, err := temporary.Seek(0, io.SeekStart); err != nil {
				_ = response.Body.Close()
				_ = temporary.Close()
				return 0, fmt.Errorf("restart download %s: %w", target, err)
			}
			written = 0
			if kind.mediaType == "music" {
				contentType = response.Header.Get("Content-Type")
			}
			if response.ContentLength >= 0 || kind.mediaType != "music" {
				expected = response.ContentLength
			}
		default:
			_ = response.Body.Close()
			_ = temporary.Close()
			return 0, fmt.Errorf("resume %s returned HTTP %d", target, response.StatusCode)
		}
	}

	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return 0, fmt.Errorf("sync %s: %w", target, err)
	}
	if err := kind.validateDownloadedContent(temporary, written, contentType, target); err != nil {
		_ = temporary.Close()
		return 0, fmt.Errorf("validate %s: %w", target, err)
	}
	if err := temporary.Close(); err != nil {
		return 0, fmt.Errorf("close %s: %w", target, err)
	}
	if err := os.Rename(temporaryPath, target); err != nil {
		return 0, fmt.Errorf("finish %s: %w", target, err)
	}
	return written, nil
}

func parseContentRange(value string) (start, end, total int64, ok bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "bytes ") {
		return 0, 0, 0, false
	}
	rangeAndTotal := strings.Split(strings.TrimPrefix(value, "bytes "), "/")
	if len(rangeAndTotal) != 2 || rangeAndTotal[1] == "*" {
		return 0, 0, 0, false
	}
	bounds := strings.Split(rangeAndTotal[0], "-")
	if len(bounds) != 2 {
		return 0, 0, 0, false
	}
	start, errStart := strconv.ParseInt(bounds[0], 10, 64)
	end, errEnd := strconv.ParseInt(bounds[1], 10, 64)
	total, errTotal := strconv.ParseInt(rangeAndTotal[1], 10, 64)
	return start, end, total, errStart == nil && errEnd == nil && errTotal == nil && start >= 0 && end >= start && total > end
}

func (kind mediaKind) validateDownloadedContent(file *os.File, size int64, contentType, target string) error {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	wav := mediaType == "audio/wav" || mediaType == "audio/x-wav" || strings.EqualFold(filepath.Ext(target), ".wav")
	if !wav && kind.mediaType != "music" {
		return nil
	}
	header := make([]byte, 12)
	if _, err := file.ReadAt(header, 0); err != nil {
		return fmt.Errorf("read audio header: %w", err)
	}
	// Proxies can use application/octet-stream. Verify the assembled file
	// even when its label is absent or incorrectly claims to be audio.
	if !wav && string(header[:4]) != "RIFF" {
		switch {
		case string(header[:4]) == "fLaC" && size > 42, string(header[:5]) == "OggS\x00" && size > 27:
			return nil
		case string(header[:3]) == "ID3":
			// An ID3v2 tag alone contains no audio. Its length uses seven bits per byte.
			var tagSize int64
			for _, b := range header[6:10] {
				if b > 127 {
					return fmt.Errorf("invalid ID3 tag length")
				}
				tagSize = tagSize<<7 | int64(b)
			}
			if _, err := file.ReadAt(header, 10+tagSize); err != nil {
				return fmt.Errorf("read audio after ID3 tag: %w", err)
			}
		}
		if header[0] == 0xff && header[1]&0xe0 == 0xe0 && header[1]&0x06 != 0 {
			return nil
		}
		return fmt.Errorf("unrecognized music file header")
	}
	if string(header[:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return fmt.Errorf("response is not a RIFF/WAVE file")
	}
	declared := int64(binary.LittleEndian.Uint32(header[4:8])) + 8
	if declared != size {
		return fmt.Errorf("WAV header declares %d bytes but received %d", declared, size)
	}
	return nil
}

// extForContentType names the file after what arrived rather than after what was
// asked for. A provider that answered with a JPEG when PNG was requested has
// still answered with a JPEG, and a file named otherwise is a file that opens
// wrong.
func extForContentType(contentType, fallback string) string {
	ct, _, err := mime.ParseMediaType(contentType)
	if err != nil || ct == "" {
		return fallback
	}
	switch ct {
	// Pinned, because mime.ExtensionsByType is ordered by the platform's own
	// database: it answers ".jpe" for image/jpeg on some machines.
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "video/x-matroska":
		return ".mkv"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/flac":
		return ".flac"
	case "audio/ogg":
		return ".ogg"
	case "model/gltf-binary":
		return ".glb"
	case "model/gltf+json":
		return ".gltf"
	case "model/obj":
		return ".obj"
	case "model/stl":
		return ".stl"
	case "application/zip":
		// Several 3D workflows answer with a bundle: the mesh, its textures
		// and a material file are one download.
		return ".zip"
	}
	if exts, eerr := mime.ExtensionsByType(ct); eerr == nil && len(exts) > 0 {
		return exts[0]
	}
	return fallback
}
