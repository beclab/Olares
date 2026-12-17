package utils

import (
	"context"
	"os"

	bflconst "bytetrade.io/web3os/bfl/pkg/constants"
	"github.com/shirou/gopsutil/v4/process"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"
	"testing"

	"github.com/beclab/Olares/daemon/pkg/nets"
)

func TestFindProc(t *testing.T) {
	// An interactive login process is not guaranteed on a build host.
	me, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	name, err := me.NameWithContext(t.Context())
	if err != nil || name == "" {
		t.Fatalf("current process name unavailable: %v", err)
	}
	procs, err := FindProcByName(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if p.Pid == me.Pid {
			return
		}
	}
	t.Fatal("the matching process list omitted the running test")
}

func TestTerminusInit(t *testing.T) {
	index := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	informerMu.Lock()
	old, synced := userLister, usersSynced
	userLister = cache.NewGenericLister(index, UserGVR.GroupResource())
	usersSynced = func() bool { return true }
	informerMu.Unlock()
	t.Cleanup(func() { informerMu.Lock(); defer informerMu.Unlock(); userLister, usersSynced = old, synced })
	check := func(ready, failed bool) {
		t.Helper()
		got, bad, err := IsTerminusInitialized(t.Context(), nil)
		if err != nil || got != ready || bad != failed {
			t.Fatalf("activation got ready=%t failed=%t err=%v, expected %t/%t", got, bad, err, ready, failed)
		}
	}
	check(false, false)
	user := new(unstructured.Unstructured)
	user.SetName("alice")
	set := func(role, status string) {
		t.Helper()
		user.SetAnnotations(map[string]string{bflconst.UserAnnotationOwnerRole: role, bflconst.UserTerminusWizardStatus: status})
		if err := index.Update(user.DeepCopy()); err != nil {
			t.Fatal(err)
		}
	}
	set("member", string(bflconst.Completed))
	check(false, false)
	set(RoleOwner, "")
	check(false, false)
	set(RoleOwner, string(bflconst.NetworkActivateFailed))
	check(false, true)
	set(RoleOwner, string(bflconst.SystemActivateFailed))
	check(false, true)
	set(RoleOwner, string(bflconst.Completed))
	check(true, false)
}

func TestIPs(t *testing.T) {
	ips, err := nets.GetInternalIpv4Addr()
	if err != nil {
		t.Log(err)
		t.Fail()
		return
	}

	t.Log(ips)
}

func TestMasterNodeIP(t *testing.T) {
	add, err := MasterNodeIp(false)
	if err != nil {
		t.Log(err)
		t.Fail()
		return
	}

	t.Log(add)
}

func TestDetectedUse(t *testing.T) {
	DetectdUsbDevices(context.Background())
}

func TestGetGpu(t *testing.T) {
	s, err := GetGpuInfo()
	if err != nil {
		t.Log(err)
		t.Fail()
		return
	}

	if len(s) == 0 {
		t.Log("no gpu info")
		return
	}

	t.Log(s)
}

func TestFindCommand(t *testing.T) {
	cmd, err := findCommand(context.Background(), "ls")
	if err != nil {
		t.Log(err)
		t.Fail()
		return
	}

	t.Log(cmd)
}
