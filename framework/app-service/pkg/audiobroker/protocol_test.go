package audiobroker

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"testing"
)

func TestWriteControlMessageDoesNotPrefixFollowingPCM(t *testing.T) {
	for _, value := range []any{
		BrokerRequest{Ticket: "ticket", Operation: OperationPlayback, Ref: "audio-a", Direction: "playback"},
		BrokerResponse{OK: true},
	} {
		// Start with bytes that JSON considers whitespace. A receiver must not
		// trim them because all byte values are valid PCM.
		pcm := []byte{0x0a, 0x20, 0x0d, 0x09, 0x00, 0xff, 0x7f, 0x80}
		var wire bytes.Buffer
		if err := WriteControlMessage(&wire, value); err != nil {
			t.Fatal(err)
		}
		wire.Write(pcm)

		decoder := json.NewDecoder(&wire)
		switch value.(type) {
		case BrokerRequest:
			var decoded BrokerRequest
			if err := decoder.Decode(&decoded); err != nil {
				t.Fatal(err)
			}
		case BrokerResponse:
			var decoded BrokerResponse
			if err := decoder.Decode(&decoded); err != nil {
				t.Fatal(err)
			}
		}
		got, err := io.ReadAll(io.MultiReader(decoder.Buffered(), &wire))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, pcm) {
			t.Fatalf("PCM changed after control message: got % x, want % x", got, pcm)
		}
	}
}

type shortWriter struct {
	bytes.Buffer
}

func (w *shortWriter) Write(data []byte) (int, error) {
	if len(data) > 3 {
		data = data[:3]
	}
	return w.Buffer.Write(data)
}

func TestWriteControlMessageHandlesShortWrites(t *testing.T) {
	writer := &shortWriter{}
	response := BrokerResponse{OK: true}
	if err := WriteControlMessage(writer, response); err != nil {
		t.Fatal(err)
	}
	var decoded BrokerResponse
	if err := json.Unmarshal(writer.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != response {
		t.Fatalf("decoded=%+v want=%+v", decoded, response)
	}
}
