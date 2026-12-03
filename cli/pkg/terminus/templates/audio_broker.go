package templates

import (
	"text/template"

	"github.com/lithammer/dedent"
)

var AudioBrokerService = template.Must(template.New("olares-audio-broker.service").Parse(
	dedent.Dedent(`[Unit]
Description=Olares Bluetooth audio broker
After=bluetooth.service user@{{ .UID }}.service
Wants=bluetooth.service
StartLimitIntervalSec=0

[Service]
Type=simple
User={{ .User }}
Environment=XDG_RUNTIME_DIR=/run/user/{{ .UID }}
Environment=PULSE_SERVER=unix:/run/user/{{ .UID }}/pulse/native
Environment=AUDIO_HOST_UID={{ .UID }}
Environment=AUDIO_BROKER_AUTHORIZATION_URL={{ .AuthorizationURL }}
ExecStart=/usr/local/bin/olares-audio-broker
RuntimeDirectory=olares-audio-broker
RuntimeDirectoryMode=0755
RuntimeDirectoryPreserve=yes
Restart=always
RestartSec=5s
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict

[Install]
WantedBy=multi-user.target
`)))
