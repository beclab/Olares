package router

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/cmdutil"
	"github.com/spf13/cobra"
)

func newCallSpeechGenerationCommand(f *cmdutil.Factory) *cobra.Command {
	var opts mediaOptions
	var model, voice, audioFormat string
	var noWait bool
	cmd := &cobra.Command{
		Use:   "speech [text…]",
		Short: "generate speech as an asynchronous media job",
		Long: `Create a speech generation in the selected model's workbench.

Choose a model that supports speech generations with --model. The command
waits for the audio by default. With --no-wait it returns the generation ID,
and --id collects that same generation later. If the submission loses its
receipt, retry the same request with the original --idempotency-key.

For direct text-to-speech synthesis through the model's speech endpoint, use
"router call speak".

Examples:
  olares-cli router call speech --model <model-id> --no-wait --idempotency-key reading-1 -- "Read this aloud."
  olares-cli router call speech --id <generation-id> --out speech.wav
`,
		Args: cobra.ArbitraryArgs,
		RunE: func(c *cobra.Command, args []string) error {
			base := "/v2/generations"
			if resolveDataPlaneAuth(opts.APIKey).Mode == authHost {
				base = epGenerations
			}
			kind := mediaKind{
				noun: "speech", verb: "speech", submitPath: base, defaultExt: ".wav",
				get:     func(id string) string { return base + "/" + url.PathEscape(id) },
				content: func(id string) string { return base + "/" + url.PathEscape(id) + "/content" },
			}
			run := opts
			run.Wait = !noWait
			run.Idempotent = true
			if run.ID != "" {
				if len(args) > 0 || c.Flags().Changed("voice") || c.Flags().Changed("format") || c.Flags().Changed("idempotency-key") {
					return fmt.Errorf("--id collects an existing generation and takes no synthesis options")
				}
				return runMedia(c.Context(), f, kind, run)
			}
			text := strings.Join(args, " ")
			if strings.TrimSpace(model) == "" || strings.TrimSpace(text) == "" {
				return fmt.Errorf("--model and speech text are required")
			}
			if audioFormat != "wav" && audioFormat != "mp3" {
				return fmt.Errorf("--format must be wav or mp3")
			}
			body := map[string]any{
				"model": strings.TrimSpace(model), "operation": "generate", "prompt": text,
				"output": map[string]string{"format": audioFormat},
			}
			if voice = strings.TrimSpace(voice); voice != "" {
				body["speech"] = map[string]string{"voice": voice}
			}
			run.Body = body
			return runMedia(c.Context(), f, kind, run)
		},
	}
	cmd.Flags().StringVar(&model, "model", "", "model as listed by Router; required for submission")
	cmd.Flags().StringVar(&voice, "voice", "", "voice ID for the selected model")
	cmd.Flags().StringVar(&audioFormat, "format", "wav", "audio format: wav or mp3")
	cmd.Flags().StringVar(&opts.Out, "out", "", "write the audio to this path")
	cmd.Flags().StringVar(&opts.ID, "id", "", "collect an existing generation")
	cmd.Flags().StringVar(&opts.IdempotencyKey, "idempotency-key", "", "stable key for repeating the same submission")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "print the generation ID and return")
	cmd.Flags().DurationVar(&opts.Timeout, "timeout", 15*time.Minute, "stop waiting after this long; the task continues")
	cmd.Flags().StringVar(&opts.APIKey, "api-key", "", dataPlaneKeyFlagUsage)
	addOutputFlag(cmd, &opts.OutputIn)
	return cmd
}
