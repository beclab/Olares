package hostruntime

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const maxDescriptors = 253

// Native PipeWire exchanges shared-memory descriptors over its Unix connection.
// Forward the protocol and ownership of its descriptors without opening or
// touching PCM buffers. Closing the proxy also disconnects accepted clients.
func forwardNative(dst, src *net.UnixConn) error {
	data := make([]byte, 65536)
	control := make([]byte, syscall.CmsgSpace(maxDescriptors*4))
	for {
		n, cn, flags, _, err := src.ReadMsgUnix(data, control)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		if cn == 0 {
			if _, err := dst.Write(data[:n]); err != nil {
				return err
			}
			continue
		}

		messages, parseErr := syscall.ParseSocketControlMessage(control[:cn])
		var descriptors []int
		for i := range messages {
			message := &messages[i]
			if message.Header.Level != syscall.SOL_SOCKET || message.Header.Type != syscall.SCM_RIGHTS {
				parseErr = fmt.Errorf("unexpected Unix control message")
				continue
			}
			rights, err := syscall.ParseUnixRights(message)
			if err != nil {
				parseErr = err
			}
			descriptors = append(descriptors, rights...)
		}
		if parseErr != nil || flags&syscall.MSG_CTRUNC != 0 {
			closeDescriptors(descriptors)
			return fmt.Errorf("invalid PipeWire descriptor message (%v)", parseErr)
		}
		written, _, err := dst.WriteMsgUnix(data[:n], control[:cn], nil)
		closeDescriptors(descriptors)
		if err != nil {
			return err
		}
		if written < n {
			if _, err := dst.Write(data[written:n]); err != nil {
				return err
			}
		}
	}
}

func closeDescriptors(descriptors []int) {
	for _, fd := range descriptors {
		_ = syscall.Close(fd)
	}
}

type socketProxy struct {
	listener *net.UnixListener
	target   *net.UnixAddr
	mu       sync.Mutex
	clients  map[*net.UnixConn]struct{}
	done     chan struct{}
	wg       sync.WaitGroup
}

func listenProxy(directory, name, target string) (*socketProxy, error) {
	if err := secureDirectory(directory, 0755); err != nil {
		return nil, err
	}
	socket := filepath.Join(directory, name)
	if existing, err := os.Lstat(socket); !os.IsNotExist(err) {
		if err != nil {
			return nil, err
		}
		if existing.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", socket)
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: socket})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socket, 0666); err != nil {
		_ = listener.Close()
		return nil, err
	}
	proxy := &socketProxy{
		listener: listener,
		target:   &net.UnixAddr{Net: "unix", Name: target},
		clients:  make(map[*net.UnixConn]struct{}),
		done:     make(chan struct{}),
	}
	proxy.wg.Add(1)
	go proxy.serve()
	return proxy, nil
}

func secureDirectory(path string, permission os.FileMode) error {
	if err := os.Mkdir(path, permission); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("unsafe Bluetooth audio directory: %s", path)
	}
	return nil
}

func (proxy *socketProxy) serve() {
	defer proxy.wg.Done()
	for {
		client, err := proxy.listener.AcceptUnix()
		if err != nil {
			return
		}
		proxy.mu.Lock()
		select {
		case <-proxy.done:
			_ = client.Close()
			proxy.mu.Unlock()
			return
		default:
			proxy.clients[client] = struct{}{}
		}
		proxy.wg.Add(1)
		proxy.mu.Unlock()
		go proxy.handle(client)
	}
}

func (proxy *socketProxy) handle(client *net.UnixConn) {
	defer proxy.wg.Done()
	defer func() {
		_ = client.Close()
		proxy.mu.Lock()
		delete(proxy.clients, client)
		proxy.mu.Unlock()
	}()
	connection, err := net.DialTimeout("unix", proxy.target.Name, 2*time.Second)
	if err != nil {
		return
	}
	server := connection.(*net.UnixConn)
	defer server.Close()
	done := make(chan struct{})
	go func() {
		_ = forwardNative(server, client)
		_ = server.Close()
		_ = client.Close()
		close(done)
	}()
	_ = forwardNative(client, server)
	_ = client.Close()
	_ = server.Close()
	<-done
}

func (proxy *socketProxy) close() {
	proxy.mu.Lock()
	close(proxy.done)
	_ = proxy.listener.Close()
	for client := range proxy.clients {
		_ = client.Close()
	}
	proxy.mu.Unlock()
	proxy.wg.Wait()
}
