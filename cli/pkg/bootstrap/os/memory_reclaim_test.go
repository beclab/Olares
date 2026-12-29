package os

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConfigureMemoryReclaim(t *testing.T) {
	// Run the installation script against a temporary filesystem and a fake sysctl.
	root := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0755))
	}
	check := func(name, want string) {
		data, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		require.Equal(t, want, string(data), name)
	}
	run := func() {
		t.Helper()
		script := strings.NewReplacer("/etc/", "./etc/", "/sys/", "./sys/").Replace(configureMemoryReclaim)
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Dir = root
		cmd.Env = []string{"PATH=" + root + ":/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}
	write("systemd-detect-virt", "#!/bin/sh\nexit 0\n")
	write("sysctl", "#!/bin/sh\ncp \"$3\" applied\n")
	run()
	require.NoDirExists(t, filepath.Join(root, "etc"))

	write("systemd-detect-virt", "#!/bin/sh\nexit 1\n")
	const ttl = "sys/kernel/mm/lru_gen/min_ttl_ms"
	const chunks = "sys/module/nvidia_uvm/parameters/uvm_cpu_chunk_allocation_sizes"
	const sysctl = "etc/sysctl.d/99-zz-olares-memory.conf"
	const tmpfiles = "etc/tmpfiles.d/olares-memory.conf"
	const modprobe = "etc/modprobe.d/olares-nvidia-uvm.conf"
	run() // Neither MGLRU nor the NVIDIA module is present yet.
	require.NoDirExists(t, filepath.Join(root, "sys"))
	check(modprobe, "options nvidia_uvm uvm_cpu_chunk_allocation_sizes=69632\n")

	write(ttl, "1000\n")
	write(chunks, "2166784\n")
	write(sysctl, "vm.watermark_scale_factor = 320\n")
	write(tmpfiles, "w- ./"+ttl+" - - - - 1000\n")
	run()
	run()
	check(ttl, "0\n")
	check(chunks, "69632\n")
	const watermarks = "vm.watermark_boost_factor = 0\nvm.watermark_scale_factor = 40\n"
	check(sysctl, watermarks)
	check("applied", watermarks)
	check(tmpfiles, "w- ./"+ttl+" - - - - 0\nw- ./"+chunks+" - - - - 69632\n")
	check(modprobe, "options nvidia_uvm uvm_cpu_chunk_allocation_sizes=69632\n")
	require.Contains(t, clusterFiles, "/"+modprobe)
}
