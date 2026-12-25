package utils

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"sync"

	"github.com/google/uuid"
)

const CHECK_CONNECTIVITY_URL = "http://connectivity-check.ubuntu.com/"

var (
	networkChangedNotify map[string]bool
	networkChangedMu     sync.Mutex
)

// Connectivity is what an interface can reach.
type Connectivity int

const (
	// ConnectivityNone means the check got no usable answer.
	ConnectivityNone Connectivity = iota
	// ConnectivityPortal means something answered in place of the internet,
	// which is what a network that wants a web sign-in does.
	ConnectivityPortal
	// ConnectivityFull means the internet itself answered.
	ConnectivityFull
)

// connectivityCheckTimeout bounds the whole request. A connect timeout alone
// leaves the check hanging on a peer that accepts and never replies.
const connectivityCheckTimeout = "10"

// CheckInterfaceIPv4Connectivity requests CHECK_CONNECTIVITY_URL through the
// given interface.
func CheckInterfaceIPv4Connectivity(ctx context.Context, interfaceName string) Connectivity {
	return checkConnectivity(ctx, CHECK_CONNECTIVITY_URL, "-4", "--interface", interfaceName)
}

// CheckInterfaceIPv6Connectivity is CheckInterfaceIPv4Connectivity over IPv6.
func CheckInterfaceIPv6Connectivity(ctx context.Context, interfaceName string) Connectivity {
	return checkConnectivity(ctx, CHECK_CONNECTIVITY_URL, "-6", "--interface", interfaceName)
}

func checkConnectivity(ctx context.Context, url string, args ...string) Connectivity {
	args = append(args, "--connect-timeout", "5", "--max-time", connectivityCheckTimeout,
		"-s", "-o", "/dev/null", "-D", "-", url)
	headers, err := exec.CommandContext(ctx, "curl", args...).Output()
	if err != nil {
		return ConnectivityNone
	}
	return connectivityFromHeaders(headers)
}

// connectivityFromHeaders judges the answer rather than its arrival. A sign-in
// page is served with a perfectly good 200 or 302, so only the reply the check
// address itself gives counts as the internet.
func connectivityFromHeaders(raw []byte) Connectivity {
	response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(raw)), nil)
	if err != nil {
		return ConnectivityNone
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent &&
		response.Header.Get("X-NetworkManager-Status") == "online" {
		return ConnectivityFull
	}
	if response.StatusCode >= http.StatusInternalServerError {
		// The check address or a proxy is broken; nobody is asking for a login.
		return ConnectivityNone
	}
	return ConnectivityPortal
}

func MaskFromCIDR(bits int) (string, error) {
	if bits < 0 || bits > 32 {
		return "", fmt.Errorf("invalid bits: %d", bits)
	}
	mask := net.CIDRMask(bits, 32)
	return fmt.Sprintf("%d.%d.%d.%d", mask[0], mask[1], mask[2], mask[3]), nil
}

func NotifyNetworkChanged() {
	networkChangedMu.Lock()
	defer networkChangedMu.Unlock()
	for key := range networkChangedNotify {
		networkChangedNotify[key] = true
	}
}

func RegisterNetworkChangedNotify() func() bool {
	networkChangedMu.Lock()
	defer networkChangedMu.Unlock()
	if networkChangedNotify == nil {
		networkChangedNotify = make(map[string]bool)
	}
	notifyId := uuid.New().String()
	networkChangedNotify[notifyId] = false
	return func() bool {
		networkChangedMu.Lock()
		defer networkChangedMu.Unlock()
		changed := networkChangedNotify[notifyId]
		networkChangedNotify[notifyId] = false
		return changed
	}
}
