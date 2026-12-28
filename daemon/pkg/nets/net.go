package nets

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/beclab/Olares/daemon/pkg/commands"
	"github.com/gofiber/fiber/v2/log"
	"github.com/libp2p/go-netroute"
	pkg_errors "github.com/pkg/errors"
	"github.com/txn2/txeh"
	"k8s.io/klog/v2"
)

type NetInterface struct {
	Iface *net.Interface
	IP    string
}

func GetInternalIpv4Addr(opts ...any) (internalAddrs []*NetInterface, err error) {
	ignoreNotConnected := true

	if len(opts) > 0 {
		if v, ok := opts[0].(bool); ok {
			ignoreNotConnected = v
		}
	}

	// get the IP address of the interface connected to the default gateway
	// by checking the route table
	r, err := netroute.New()
	if err != nil {
		return nil, pkg_errors.Wrap(err, "failed to get the default route")
	}

	gatewayInf, _, _, err := r.Route(net.IPv4(0, 0, 0, 0))
	if err != nil {
		return nil, pkg_errors.Wrap(err, "failed to get the default route")
	}

	return listIpv4Interfaces(gatewayInf.Name, ignoreNotConnected)
}

// ListHostInterfaces lists the wired and Wi-Fi interfaces, with or without an
// address. Unlike GetInternalIpv4Addr it answers when there is no default
// route: that is what a machine with no cable or no DHCP lease looks like, and
// exactly when somebody needs to see its interfaces. Callers that take the
// missing route as "network not ready" must keep using GetInternalIpv4Addr.
func ListHostInterfaces() ([]*NetInterface, error) {
	gateway := ""
	if r, err := netroute.New(); err == nil {
		if inf, _, _, err := r.Route(net.IPv4(0, 0, 0, 0)); err == nil && inf != nil {
			gateway = inf.Name
		}
	}
	return listIpv4Interfaces(gateway, false)
}

// HasCarrier reports whether the interface has a link, i.e. a cable is plugged
// in at both ends. It is nil when the kernel does not say.
func HasCarrier(iface string) *bool {
	data, err := os.ReadFile(filepath.Join("/sys/class/net", iface, "carrier"))
	if err != nil {
		return nil
	}
	carrier := strings.TrimSpace(string(data)) == "1"
	return &carrier
}

func listIpv4Interfaces(gateway string, ignoreNotConnected bool) (internalAddrs []*NetInterface, err error) {
	var addrs []net.Addr
	iefs, err := net.Interfaces()
	if err != nil {
		klog.Error("list network interfaces error, ", err)
		return
	}

	for _, ief := range iefs {
		switch {
		case strings.HasPrefix(ief.Name, "eth"):
		case strings.HasPrefix(ief.Name, "en"):
		case strings.HasPrefix(ief.Name, "wl"):
		case gateway != "" && ief.Name == gateway:
		default:
			continue
		}

		if (ief.Flags & net.FlagUp) == 0 {
			// inactive
			continue
		}

		if addrs, err = ief.Addrs(); err != nil {
			klog.Error("get interface address error, ", err, ", ", ief.Name)
			return
		}

		var ipv4Addr net.IP
		for _, addr := range addrs { // get ipv4 address
			if ipv4Addr = addr.(*net.IPNet).IP.To4(); len(ipv4Addr) > 0 {
				break
			}
		}

		var ipv4String string
		if len(ipv4Addr) == 0 {
			klog.V(8).Infof("interface %s don't have an ipv4 address\n", ief.Name)
			if ignoreNotConnected {
				continue
			}
		} else {

			if !ipv4Addr.IsGlobalUnicast() {
				klog.V(8).Infof("interface %s don't have a valid ipv4 address\n", ief.Name)
				// A link-local address is what is left when DHCP failed: as
				// good as none, but the interface is still there.
				if ignoreNotConnected {
					continue
				}
			} else {
				ipv4String = ipv4Addr.String()
			}
		}

		// ethernet in priority
		if strings.HasPrefix(ief.Name, "eth") {
			internalAddrs = append([]*NetInterface{{&ief, ipv4String}}, internalAddrs...)
		} else {
			internalAddrs = append(internalAddrs, &NetInterface{&ief, ipv4String})
		}
	}

	return
}

func GetHostIp() (addr string, err error) {
	addrs, err := LookupHostIps()
	if err != nil {
		return
	}

	if len(addrs) == 0 {
		err = errors.New("host ip not found")
		return
	}

	addr = addrs[0]
	return
}

func LookupHostIps() (addrs []string, err error) {
	hostname, err := os.Hostname()
	if err != nil {
		klog.Error("get hostname error, ", err)
		return
	}

	// Read the explicit selection directly; hostname resolution can still cache
	// the previous IP after change-host updates /etc/hosts.
	if addr, e := GetHostIpFromHostsFile(hostname); e == nil {
		if ip := net.ParseIP(addr); ip != nil && ip.To4() != nil && ip.IsGlobalUnicast() {
			return []string{ip.To4().String()}, nil
		}
	}

	ips, err := net.LookupIP(hostname)
	if err != nil {
		klog.Error("get host ip error, ", err, ", ", hostname)
		return
	}

	for _, ip := range ips {
		ipv4 := ip.To4()
		if ipv4 != nil && ipv4.IsGlobalUnicast() {
			addr := ipv4.String()
			addrs = append(addrs, addr)
		}
	}

	if len(addrs) == 0 {
		// lookup in hosts file
		if ip, e := GetHostIpFromHostsFile(hostname); e == nil && len(ip) > 0 {
			addrs = append(addrs, ip)
		} else {
			err = errors.New("host ip not found")
		}
	}
	return
}

func GetHostIpInterface() (*net.Interface, error) {
	hostIp, err := GetHostIp()
	if err != nil {
		return nil, err
	}

	return GetInterfaceByIp(hostIp)
}

func GetInterfaceByIp(ip string) (*net.Interface, error) {
	var (
		iefs     []net.Interface
		addrs    []net.Addr
		ipv4Addr net.IP
		err      error
	)

	if iefs, err = net.Interfaces(); err != nil {
		klog.Error("list network interfaces error, ", err)
		return nil, err
	}

	for _, ief := range iefs {
		if addrs, err = ief.Addrs(); err != nil {
			klog.Error("get interface address error, ", err, ", ", ief.Name)
			return nil, err
		}

		for _, addr := range addrs { // get ipv4 address
			if ipv4Addr = addr.(*net.IPNet).IP.To4(); ipv4Addr != nil && ipv4Addr.String() == ip {
				return &ief, nil
			}
		}
	}

	return nil, errors.New("interface is not found")
}

func WriteIpToHostsFile(ip, domain string) error {
	return WriteToHostsFile([]*HostsItem{
		{
			IP:   ip,
			Host: domain,
		},
	})
}

func WriteToHostsFile(items []*HostsItem) error {
	hosts, err := txeh.NewHostsDefault()
	if err != nil {
		klog.Error("read hosts file error, ", err)
		return err
	}

	for _, i := range items {
		if _, err := netip.ParseAddr(i.IP); err != nil {
			klog.Error("invalid ip address, ", err, ", ", i.IP)
			return err
		}

		// force update domain
		hosts.RemoveHost(i.Host)

		hosts.AddHost(i.IP, i.Host)
	}

	err = hosts.Save()
	if err != nil {
		klog.Error("save hosts file error, ", err)
	}

	return err
}

func ConflictDomainIpInHostsFile(domain string) (bool, error) {
	hosts, err := txeh.NewHostsDefault()
	if err != nil {
		klog.Error("read hosts file error, ", err)
		return false, err
	}

	found := make(map[string]string)
	for _, h := range *hosts.GetHostFileLines() {
		for _, n := range h.Hostnames {
			if n != domain { // don't care
				continue
			}

			if ip, ok := found[n]; ok {
				if ip != h.Address {
					return true, nil
				}
			} else {
				found[n] = h.Address
			}
		}
	}

	// olny all addresses are same of domain should return false
	return false, nil
}

func GetHostIpFromHostsFile(domain string) (string, error) {
	hosts, err := txeh.NewHostsDefault()
	if err != nil {
		klog.Error("read hosts file error, ", err)
		return "", err
	}

	_, ip, _ := hosts.HostAddressLookup(domain, txeh.IPFamilyV4)
	return ip, nil
}

func GetMyExternalIPAddr() string {
	type httpBin struct {
		Origin string `json:"origin"`
	}

	type ifconfigMe struct {
		IPAddr     string `json:"ip_addr"`
		RemoteHost string `json:"remote_host,omitempty"`
		UserAgent  string `json:"user_agent,omitempty"`
		Port       int    `json:"port,omitempty"`
		Method     string `json:"method,omitempty"`
		Encoding   string `json:"encoding,omitempty"`
		Via        string `json:"via,omitempty"`
		Forwarded  string `json:"forwarded,omitempty"`
	}

	type externalIP struct {
		IP string `json:"ip"`
	}

	type siteConfig struct {
		url           string
		unmarshalFunc func(v []byte) string
	}

	externalIPServiceURL, err := url.JoinPath(commands.OLARES_REMOTE_SERVICE, "/myip/ip")
	if err != nil {
		klog.Error("failed to parse external IP service URL, ", err)
		return ""
	}

	sites := []siteConfig{
		{
			url: externalIPServiceURL,
			unmarshalFunc: func(v []byte) string {
				return strings.TrimSpace(string(v))
			},
		},
		{
			url: "https://httpbin.org/ip",
			unmarshalFunc: func(v []byte) string {
				var hb httpBin
				if err := json.Unmarshal(v, &hb); err == nil && hb.Origin != "" {
					return hb.Origin
				}
				return ""
			},
		},
		{
			url: "https://ifconfig.me/all.json",
			unmarshalFunc: func(v []byte) string {
				var ifMe ifconfigMe
				if err := json.Unmarshal(v, &ifMe); err == nil && ifMe.IPAddr != "" {
					return ifMe.IPAddr
				}
				return ""
			},
		},
		{
			url: "https://myexternalip.com/json",
			unmarshalFunc: func(v []byte) string {
				var extip externalIP
				if err := json.Unmarshal(v, &extip); err == nil && extip.IP != "" {
					return extip.IP
				}
				return ""
			},
		},
	}

	client := http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	for _, site := range sites {
		resp, err := client.Get(site.url)
		if err != nil {
			log.Warnf("failed to get external ip from %s, %v", site.url, err)
			continue
		}

		respBytes, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			log.Warnf("failed to read response from %s, %v", site.url, readErr)
			continue
		}

		ipStr := site.unmarshalFunc(respBytes)
		ip := net.ParseIP(ipStr)
		if ip != nil && ip.To4() != nil && !ip.IsLoopback() && !ip.IsMulticast() {
			return ipStr
		}
	}

	return ""
}

func FixHostIP(ip string) error {
	hostname, err := os.Hostname()
	if err != nil {
		klog.Error("get hostname error, ", err)
		return err
	}
	klog.Info("fix host ip: ", ip, ", ", hostname)

	return WriteIpToHostsFile(ip, hostname)
}

func GetHostsFile() ([]HostsItem, error) {
	hosts, err := txeh.NewHostsDefault()
	if err != nil {
		klog.Error("read hosts file error, ", err)
		return nil, err
	}

	var found []HostsItem
	var filters filterChain = filterChain{
		filterIpv6,
		filterHostname,
		filterBlacklist,
	}
	for _, h := range *hosts.GetHostFileLines() {
		for _, n := range h.Hostnames {
			item := HostsItem{
				IP:   h.Address,
				Host: n,
			}

			if filters.filter(&item) {
				found = append(found, item)
			}
		}
	}

	return found, nil
}

func ForceUpdateHostsFile(items []*HostsItem) error {
	hosts, err := txeh.NewHostsDefault()
	if err != nil {
		klog.Error("read hosts file error, ", err)
		return err
	}

	var filters filterChain = filterChain{
		filterIpv6,
		filterHostname,
		filterBlacklist,
	}

	// delete prev items
	for _, h := range *hosts.GetHostFileLines() {
		for _, n := range h.Hostnames {
			item := HostsItem{
				IP:   h.Address,
				Host: n,
			}

			if filters.filter(&item) {
				hosts.RemoveHost(n)
			}
		}
	}

	// add current items
	for _, i := range items {
		hosts.AddHost(i.IP, i.Host)
	}

	err = hosts.Save()
	if err != nil {
		klog.Error("save hosts file error, ", err)
	}

	return err
}

type filterChain []func(i *HostsItem) bool

func (fc filterChain) filter(i *HostsItem) bool {
	for _, f := range fc {
		if !f(i) {
			return false
		}
	}

	return true
}

func filterIpv6(i *HostsItem) bool {
	ip := net.ParseIP(i.IP)
	return ip.To4() != nil // ipv4 is valid
}

func filterHostname(i *HostsItem) bool {
	hostname, err := os.Hostname()
	if err != nil {
		klog.Error("get hostname error, ", err)
		return false
	}

	return i.Host != hostname
}

func filterBlacklist(i *HostsItem) bool {
	for _, b := range internalHostsItem {
		if strings.Contains(i.Host, b) {
			return false
		}
	}

	return true
}
