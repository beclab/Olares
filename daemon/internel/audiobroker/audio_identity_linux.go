//go:build linux

package audiobroker

import (
	"path/filepath"
	"strconv"
	"syscall"
)

const preferredAudioHostUID uint32 = 1000

func discoverAudioUID() string {
	patterns := []string{"/run/user/*/pulse/native", "/run/user/*/pipewire-0"}
	var candidates []uint32
	for _, pattern := range patterns {
		paths, _ := filepath.Glob(pattern)
		for _, path := range paths {
			var stat syscall.Stat_t
			if syscall.Stat(path, &stat) == nil && stat.Uid != 0 {
				candidates = append(candidates, stat.Uid)
			}
		}
	}
	return preferredAudioUID(candidates)
}

func preferredAudioUID(candidates []uint32) string {
	var selected uint32
	for _, uid := range candidates {
		if uid == preferredAudioHostUID {
			return strconv.FormatUint(uint64(uid), 10)
		}
		if uid != 0 && (selected == 0 || uid < selected) {
			selected = uid
		}
	}
	if selected == 0 {
		return ""
	}
	return strconv.FormatUint(uint64(selected), 10)
}
