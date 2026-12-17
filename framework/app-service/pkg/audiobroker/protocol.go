package audiobroker

import (
	"encoding/json"
	"io"
)

const (
	OperationCapture  = "capture"
	OperationPlayback = "playback"
)

type BrokerRequest struct {
	Ticket    string `json:"ticket"`
	Operation string `json:"operation"`
	Ref       string `json:"ref,omitempty"`
	Direction string `json:"direction,omitempty"`
}

type BrokerResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// WriteControlMessage writes one JSON control message without a delimiter.
// The control message is immediately followed by raw PCM on the same socket;
// json.Encoder.Encode must not be used here because its trailing newline would
// become the first byte of the audio stream.
func WriteControlMessage(writer io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	for len(data) > 0 {
		written, writeErr := writer.Write(data)
		if written > 0 {
			data = data[written:]
		}
		if writeErr != nil {
			return writeErr
		}
		if written == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

type BluetoothAudioCapabilityAuthorization struct {
	SessionRef     string   `json:"sessionRef"`
	HolderEpoch    int64    `json:"holderEpoch"`
	Ref            string   `json:"ref"`
	AdapterRef     string   `json:"adapterRef"`
	Adapter        string   `json:"adapter"`
	Address        string   `json:"address"`
	Direction      string   `json:"direction"`
	Backend        string   `json:"backend"`
	SessionManager string   `json:"sessionManager"`
	Profiles       []string `json:"profiles,omitempty"`
	Ticket         string   `json:"ticket,omitempty"`
}
