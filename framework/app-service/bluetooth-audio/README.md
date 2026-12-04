# Isolated Bluetooth audio for Workloads

Olares grants a Workload access to an input or output on a particular paired Bluetooth device. Applications connect to a scoped native PipeWire remote with standard clients such as `pw-record` and `pw-play`. WirePlumber handles device profiles and routing. Each application manages its own recording duration, files, and playback workflow.

## Enable a node

1. Deploy the app-service admission and API changes from this branch. The Workloads Settings client must support the Bluetooth audio input and output types to configure them in the UI.
2. Verify that BlueZ and the host audio session are running, with PipeWire SecurityContext support and WirePlumber 0.5.19 or later. Make sure the headset is paired on the target node. Set the DaemonSet's `host-sound` path to the host audio user's runtime directory. The supplied manifest uses `/run/user/1000` and the session's privileged `pipewire-0-manager` socket.
3. Install `wireplumber/wireplumber.conf.d/60-olares-bluetooth-audio.conf` under `/etc/wireplumber/wireplumber.conf.d/` and `wireplumber/scripts/olares-bluetooth-audio.lua` under `/usr/share/wireplumber/scripts/`. Restart WirePlumber in the host audio session.
4. Build the provider image from `framework/app-service` using `Dockerfile.bluetooth-audio` and make it available to the target node. Set the image in `daemonset.yaml` and deploy that manifest. Label the node `app.bytetrade.io/bluetooth-audio=enabled` to opt in.
5. Apply Workloads changes and recreate any legacy Bluetooth Pods on the node. The provider withholds isolated audio while a legacy, broad BlueZ proxy remains active. Removing the label disables the isolated audio provider on that node.

The node provider runs with system privileges to create native PipeWire security contexts and reconcile platform grants. The authorized application container receives a read-only mount of its scoped socket directory and uses the injected `PIPEWIRE_RUNTIME_DIR` and `PIPEWIRE_REMOTE`. The host manager socket stays with the provider.

On a headless node, keep the designated host audio session running without a desktop login. If logind seat monitoring hides the Bluetooth devices, disable `monitor.bluez.seat-monitoring` in that session's WirePlumber profile. To switch from A2DP to the hands-free profile when an authorized application opens an input, the host session needs `bluetooth.autoswitch-to-headset-profile` enabled. [WirePlumber Bluetooth configuration](https://pipewire.pages.freedesktop.org/wireplumber/daemon/configuration/bluetooth.html) · [WirePlumber settings](https://pipewire.pages.freedesktop.org/wireplumber/daemon/configuration/settings.html)

## Assign a device

The receiving container declares the existing `device.audio` capability in its Manifest. Workloads exposes Bluetooth audio input and output as separate bindings in addition to the existing sound-card option. For a BLE test in the same container, also declare and assign `device.bluetooth`. The BlueZ proxy on the enabled node permits device discovery and control without providing raw audio transports.

Select the paired headset from the target node's inventory and grant the directions the container needs. A grant is scoped to the node, Application, Workload, receiving container, device, and direction. The provider withdraws the native endpoint and closes its connections once it observes that the grant is gone.

## Verify the grant

1. In a playback-only Workload, confirm `pw-dump` exposes the granted sink and no microphone or sink monitor. Try playing to the granted sink with `pw-play --target` and confirm audio comes from the chosen headset.
2. Add capture, then confirm recording with `pw-record --target` produces intelligible speech. Check that the host switches to the hands-free profile when required.
3. On a node with two headsets, repeat the same operations for the other headset. Without its grant, confirm the Workload cannot see or target that device's audio nodes. Confirm that trying a default or an unauthorized target fails.
4. While recording, remove the input grant and confirm the stream ends. In a BLE-enabled Workload, verify discovery and a standard GATT Battery Level read still work.

The node-side software checks use PipeWire 1.6 and WirePlumber 0.5.19. Hardware and cluster rollout require verification on the target Olares node.
