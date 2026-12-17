package projection

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func apiListener() Listener {
	return Listener{Namespace: "os-framework", Workload: "registered", Port: 6755, Selector: map[string]string{"tier": "app-service"}}
}

func TestListenerOwnership(t *testing.T) {
	l := apiListener()
	servers, err := Servers([]Listener{l, l})
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, object{"port": int64(6755), "accessPolicy": "deny", "proxyProtocol": "unknown", "podSelector": object{"matchLabels": object{"tier": "app-service"}}}, servers[0].Object["spec"])
	other := apiListener()
	other.Selector = map[string]string{"app": "unrelated"}
	_, err = Servers([]Listener{l, other})
	require.Error(t, err)
	other.Workload = "other"
	_, err = Servers([]Listener{l, other})
	require.Error(t, err)
	other.Selector = map[string]string{"tier": "other"}
	servers, err = Servers([]Listener{l, other})
	require.NoError(t, err)
	require.Len(t, servers, 2)
	other.Selector = nil
	_, err = Servers([]Listener{other})
	require.Error(t, err)
}
