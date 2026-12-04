package hostruntime

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestNativeProxyTransfersDescriptorsAndDisconnectsOnRevoke(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "audio-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	target := filepath.Join(root, "native.sock")
	upstream, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: target})
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	t.Run("transfer and revoke", func(t *testing.T) {
		proxy, err := listenProxy(filepath.Join(root, "scope"), "client.sock", target)
		if err != nil {
			t.Fatal(err)
		}
		closed := false
		defer func() {
			if !closed {
				proxy.close()
			}
		}()
		deadline := time.Now().Add(3 * time.Second)
		if err := upstream.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		client, err := net.DialUnix("unix", nil, proxy.listener.Addr().(*net.UnixAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		server, err := upstream.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		for _, conn := range []*net.UnixConn{client, server} {
			if err := conn.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
		}

		sample := filepath.Join(root, "payload")
		if err := os.WriteFile(sample, []byte("native audio descriptor"), 0600); err != nil {
			t.Fatal(err)
		}
		fd, err := os.Open(sample)
		if err != nil {
			t.Fatal(err)
		}
		defer fd.Close()
		if _, _, err := server.WriteMsgUnix([]byte("message"), syscall.UnixRights(int(fd.Fd())), nil); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 128)
		control := make([]byte, syscall.CmsgSpace(4))
		n, cn, _, _, err := client.ReadMsgUnix(data, control)
		if err != nil || string(data[:n]) != "message" {
			t.Fatalf("read native message: %q, %v", data[:n], err)
		}
		msgs, err := syscall.ParseSocketControlMessage(control[:cn])
		if err != nil || len(msgs) != 1 {
			t.Fatalf("expected one control message: %v, %v", msgs, err)
		}
		rights, err := syscall.ParseUnixRights(&msgs[0])
		if err != nil || len(rights) != 1 {
			t.Fatalf("expected one descriptor: %v, %v", rights, err)
		}
		received := os.NewFile(uintptr(rights[0]), "shared")
		defer received.Close()
		body, err := io.ReadAll(received)
		if err != nil || string(body) != "native audio descriptor" {
			t.Fatalf("read forwarded descriptor: %q, %v", body, err)
		}

		proxy.close()
		closed = true
		if _, err := server.Read(data); err != io.EOF {
			t.Fatalf("active upstream connection survived revocation: %v", err)
		}
	})
}
