//go:build !linux

package audiobroker

func discoverAudioUID() string { return "" }
