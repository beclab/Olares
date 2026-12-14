package audiobroker

import (
	"context"
	"errors"
	"log"
	"os/exec"
	"strings"
	"time"

	brokerprotocol "github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
	"github.com/godbus/dbus/v5"
)

const (
	blueZService      = "org.bluez"
	objectManager     = "org.freedesktop.DBus.ObjectManager"
	propertiesIface   = "org.freedesktop.DBus.Properties"
	blueZAdapterIface = "org.bluez.Adapter1"
	blueZDeviceIface  = "org.bluez.Device1"
	blueZMediaIface   = "org.bluez.MediaTransport1"

	// PipeWire and PulseAudio publish a peripheral's nodes shortly after BlueZ
	// reports the connection, so a BlueZ change is rechecked once they settle.
	blueZSettleDelay       = 3 * time.Second
	watcherInitialBackoff  = time.Second
	watcherMaximumBackoff  = time.Minute
	blueZLookupTimeout     = 5 * time.Second
	busSubscriptionTimeout = 5 * time.Second
)

// blueZObjectTree lists BlueZ object paths in the form BlueZAdapters parses.
// A system without bluetoothd simply has no Bluetooth devices.
func blueZObjectTree(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, blueZLookupTimeout)
	defer cancel()
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	err = conn.Object(blueZService, "/").CallWithContext(ctx, objectManager+".GetManagedObjects", 0).Store(&objects)
	var busErr dbus.Error
	if errors.As(err, &busErr) && (busErr.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || busErr.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	paths := make([]string, 0, len(objects))
	for path := range objects {
		paths = append(paths, string(path))
	}
	return strings.Join(paths, "\n"), nil
}

// watchBlueZ requests discovery when adapters power, peripherals connect or
// media transports change, and again after blueZSettleDelay.
func watchBlueZ(ctx context.Context, notify func()) {
	settle := time.AfterFunc(time.Hour, notify)
	settle.Stop()
	defer settle.Stop()
	changed := func() {
		notify()
		settle.Reset(blueZSettleDelay)
	}
	delay := watcherInitialBackoff
	for ctx.Err() == nil {
		conn, err := dbus.ConnectSystemBus()
		if err == nil {
			err = followBlueZ(ctx, conn, func() {
				delay = watcherInitialBackoff
				changed()
			}, changed)
			conn.Close()
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("BlueZ signal watch interrupted: %v", err)
		if !sleepContext(ctx, delay) {
			return
		}
		delay = min(delay*2, watcherMaximumBackoff)
	}
}

func followBlueZ(ctx context.Context, conn *dbus.Conn, subscribed, changed func()) error {
	signals := make(chan *dbus.Signal, 64)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	rules := [][]dbus.MatchOption{
		{dbus.WithMatchSender(blueZService), dbus.WithMatchInterface(objectManager)},
		{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, blueZService)},
	}
	for _, iface := range []string{blueZAdapterIface, blueZDeviceIface, blueZMediaIface} {
		rules = append(rules, []dbus.MatchOption{dbus.WithMatchSender(blueZService), dbus.WithMatchInterface(propertiesIface), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchArg(0, iface)})
	}
	for _, rule := range rules {
		subscribeCtx, cancel := context.WithTimeout(ctx, busSubscriptionTimeout)
		err := conn.AddMatchSignalContext(subscribeCtx, rule...)
		cancel()
		if err != nil {
			return err
		}
	}
	subscribed()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-conn.Context().Done():
			return errors.New("system bus disconnected")
		case signal, ok := <-signals:
			if !ok {
				return errors.New("system bus signal stream closed")
			}
			if relevantBlueZSignal(signal) {
				changed()
			}
		}
	}
}

// relevantBlueZSignal ignores RSSI and discovery noise, which BlueZ emits
// continuously while scanning and which cannot change audio endpoints.
func relevantBlueZSignal(signal *dbus.Signal) bool {
	switch signal.Name {
	case "org.freedesktop.DBus.NameOwnerChanged":
		name, _ := firstBodyString(signal)
		return name == blueZService
	case objectManager + ".InterfacesAdded":
		if len(signal.Body) < 2 {
			return false
		}
		interfaces, _ := signal.Body[1].(map[string]map[string]dbus.Variant)
		_, adapter := interfaces[blueZAdapterIface]
		_, media := interfaces[blueZMediaIface]
		return adapter || media
	case objectManager + ".InterfacesRemoved":
		if len(signal.Body) < 2 {
			return false
		}
		interfaces, _ := signal.Body[1].([]string)
		for _, iface := range interfaces {
			if iface == blueZAdapterIface || iface == blueZMediaIface {
				return true
			}
		}
		return false
	case propertiesIface + ".PropertiesChanged":
		iface, _ := firstBodyString(signal)
		if iface == blueZMediaIface {
			return true
		}
		if len(signal.Body) < 3 {
			return false
		}
		keys := map[string][]string{
			blueZAdapterIface: {"Powered"},
			blueZDeviceIface:  {"Connected", "ServicesResolved"},
		}[iface]
		changed, _ := signal.Body[1].(map[string]dbus.Variant)
		invalidated, _ := signal.Body[2].([]string)
		for _, key := range keys {
			if _, ok := changed[key]; ok {
				return true
			}
			for _, name := range invalidated {
				if name == key {
					return true
				}
			}
		}
		return false
	}
	return false
}

func firstBodyString(signal *dbus.Signal) (string, bool) {
	if len(signal.Body) == 0 {
		return "", false
	}
	value, ok := signal.Body[0].(string)
	return value, ok
}

// pulseSubscription runs `pactl subscribe` against the host sound server only
// while BlueZ knows a peripheral, so nodes without Bluetooth keep no child
// process and fork nothing between resyncs.
type pulseSubscription struct {
	cfg         Config
	environment []string
	notify      func()
	cancel      context.CancelFunc
	done        chan struct{}
}

func (s *pulseSubscription) set(ctx context.Context, enabled bool) {
	if enabled == (s.cancel != nil) {
		return
	}
	if !enabled {
		s.stop()
		return
	}
	subscriptionCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.cancel, s.done = cancel, done
	go func() {
		defer close(done)
		if err := runBrokerTask("PulseAudio event watcher", func() error {
			s.run(subscriptionCtx)
			return nil
		}); err != nil && subscriptionCtx.Err() == nil {
			log.Printf("PulseAudio event watcher stopped: %v", err)
		}
	}()
}

func (s *pulseSubscription) stop() {
	if s.cancel == nil {
		return
	}
	s.cancel()
	<-s.done
	s.cancel, s.done = nil, nil
}

func (s *pulseSubscription) run(ctx context.Context) {
	delay := watcherInitialBackoff
	for ctx.Err() == nil {
		command := exec.CommandContext(ctx, "pactl", "subscribe")
		command.Env = s.environment
		command.WaitDelay = time.Second
		configureAudioCommand(command, s.cfg)
		started := time.Now()
		err := brokerprotocol.FollowPulseEvents(command, s.notify, func(event brokerprotocol.PulseEvent) {
			switch event.Facility {
			case "card", "source", "sink", "server":
				s.notify()
			}
		})
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > watcherMaximumBackoff {
			delay = watcherInitialBackoff
		}
		log.Printf("host audio event subscription interrupted: %v", err)
		if !sleepContext(ctx, delay) {
			return
		}
		delay = min(delay*2, watcherMaximumBackoff)
	}
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
