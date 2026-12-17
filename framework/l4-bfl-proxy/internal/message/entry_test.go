package message

import "testing"

func TestEntrySnapshotRotationIsIndependent(t *testing.T) {
	r := &Resources{EntryMTLS: &EntryMTLSMaterial{ClientKey: "one", ClientCert: "leaf", CA: "root"}, UnavailableEntryUsers: []string{"z", "a"}, Users: []*UserInfo{{Name: "z"}, {Name: "a", CustomDomainCerts: []*CertInfo{{Domain: "z"}, {Domain: "a"}}, FileserverNodes: []*FileserverNodeInfo{{NodeName: "2"}, {NodeName: "1"}}, SSL: &SSLConfig{Zone: "tenant"}, Apps: []*AppInfo{{Name: "b"}, {Name: "a", Entrances: []*EntranceInfo{{Name: "web"}}, Ports: []*PortInfo{{Name: "tcp"}}, Settings: map[string]string{"scope": "owner"}}}}}}
	copy := r.DeepCopy()
	if !copy.Equal(r) || !copy.EntryMTLS.Ready() {
		t.Fatal("incomplete snapshot")
	}
	copy.EntryMTLS.ClientKey = "new"
	if copy.Equal(r) || r.EntryMTLS.ClientKey != "one" {
		t.Fatal("rotation lost")
	}
	copy.Sort()
	u := copy.Users[0]
	if u.Name != "a" || copy.UnavailableEntryUsers[0] != "a" || r.UnavailableEntryUsers[0] != "z" || u.FileserverNodes[0].NodeName != "1" || u.CustomDomainCerts[0].Domain != "a" || u.Apps[0].Name != "a" {
		t.Fatal("unstable snapshot")
	}
	u.SSL.Zone = "changed"
	u.Apps[0].Settings["scope"] = "changed"
	if r.Users[1].SSL.Zone != "tenant" || r.Users[1].Apps[1].Settings["scope"] != "owner" {
		t.Fatal("shallow snapshot")
	}
}
