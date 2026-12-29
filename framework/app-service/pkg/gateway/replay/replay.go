// Package replay consumes write proofs once across all platform receivers.
package replay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const stream = "os-stream"
const suffix = ".os-framework.serviceaccount.identity.os-mesh.cluster.local"

type Server struct{ Connection func() *nats.Conn }

func (s Server) Start(ctx context.Context) error {
	return s.serve(ctx, ":6756")
}
func (s Server) serve(ctx context.Context, addr string) error {
	srv := &http.Server{Addr: addr, Handler: s, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 4096}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// The mesh authenticates the receiver. Envoy compares the signed method and
// target before this call. Only a hash of the fixed issuer and JTI is stored.
func (s Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	peer, ids := r.Header.Values("L5d-Client-Id"), r.Header.Values("X-Olares-Proof")
	if r.Method != "POST" || r.URL.RequestURI() != "/consume" || r.ContentLength != 0 || len(peer) != 1 || (peer[0] != "files-server"+suffix && peer[0] != "market-sa"+suffix) || len(ids) != 1 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	id, err := uuid.Parse(ids[0])
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != ids[0] {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	nc := s.Connection()
	if nc == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	js, err := jetstream.New(nc)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	key := sha256.Sum256([]byte("https://auth.olares.system/user-assertion\x00" + ids[0]))
	ack, err := js.Publish(ctx, "os.mesh.proof."+hex.EncodeToString(key[:]), nil, jetstream.WithExpectStream(stream), jetstream.WithExpectLastSequencePerSubject(0), jetstream.WithRetryAttempts(0))
	if err != nil || ack == nil || ack.Stream != stream || ack.Duplicate || ack.Sequence == 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
