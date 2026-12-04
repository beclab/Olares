package appcfg

import "github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"

// AttachmentCapabilities uses the manifest's existing audio declaration to
// identify the receiving container. An administrator still grants each
// available Bluetooth endpoint and direction as a separate attachment.
func AttachmentCapabilities(option WorkloadOption) []WorkloadCapability {
	capabilities := append([]WorkloadCapability(nil), option.Allow...)
	for _, capability := range option.Allow {
		if capability.Type == "device.audio" && len(capability.Containers) == 1 {
			return append(capabilities,
				WorkloadCapability{Type: bluetoothaudio.Capture, Containers: capability.Containers},
				WorkloadCapability{Type: bluetoothaudio.Playback, Containers: capability.Containers},
			)
		}
	}
	return capabilities
}
