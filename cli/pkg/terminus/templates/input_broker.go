package templates

import (
	"text/template"

	"github.com/lithammer/dedent"
)

var InputBrokerService = template.Must(template.New("olares-input-broker.service").Parse(
	dedent.Dedent(`[Unit]
Description=Olares Bluetooth input broker
After=bluetooth.service k3s.service kubelet.service
Wants=bluetooth.service
ConditionPathExists=/dev/uinput
StartLimitIntervalSec=0

[Service]
Type=simple
Environment=INPUT_BROKER_SLOTS=4
ExecStart=/usr/local/bin/olares-input-broker
RuntimeDirectory=olares-input-broker
RuntimeDirectoryMode=0755
RuntimeDirectoryPreserve=yes
Restart=always
RestartSec=5s
NoNewPrivileges=true
CapabilityBoundingSet=CAP_MKNOD
ProtectHome=true
ProtectSystem=strict
DeviceAllow=/dev/uinput rw
DeviceAllow=/dev/input/* r

[Install]
WantedBy=multi-user.target
`)))
