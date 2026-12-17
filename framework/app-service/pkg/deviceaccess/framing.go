package deviceaccess

import (
	"io"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/framing"
)

const MaxFrameSize = framing.MaxSize

// MaxRequestSize bounds what the agent reads from a client. Requests carry a
// projected token and one session event, far below this limit.
const MaxRequestSize = 64 << 10

var ErrFrameTooLarge = framing.ErrTooLarge

// WriteFrame writes one length-prefixed JSON value.
func WriteFrame(w io.Writer, value any) error {
	return framing.Write(w, value)
}

// ReadFrame reads one length-prefixed JSON value.
func ReadFrame(r io.Reader, value any) error {
	return framing.Read(r, value)
}

// ReadFrameLimit reads one length-prefixed JSON value of at most limit bytes.
func ReadFrameLimit(r io.Reader, value any, limit uint32) error {
	return framing.ReadLimit(r, value, limit)
}
