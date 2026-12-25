//go:build !linux

package handlers

import (
	"errors"
	"net"
)

func peerUID(net.Conn) (uint32, error) {
	return 0, errors.New("the display socket needs Linux")
}
