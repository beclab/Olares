package nats

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"text/template"

	"github.com/mitchellh/mapstructure"
	load "github.com/nats-io/nats-server/v2/conf"
	"k8s.io/klog/v2"
)

const DefaultNatsConf = `{
  "http_port": 8222,
  "jetstream": {
    "max_file_store": 10102410241024,
    "max_memory_store": 0,
    "store_dir": "/data"
  },
  "accounts": {
    "terminus": {
      "jetstream": enabled,
      "users": [
        {
          "user": "admin",
          "password": $ADMIN_PASSWORD,
          "permissions": {
            "publish": {
              "allow": [">"]
            },
            "subscribe": {
              "allow": [">"]
            }
          }
        }
      ]
    }
  },
  "port": 4222,
  "pid_file": "/var/run/nats/nats.pid",
  "server_name": "nats-0"
}
`

const tmpl = `{
  "http_port": {{.HTTPPort}},
  "jetstream": {
    "max_file_store": {{.Jetstream.MaxFileStore}},
    "max_memory_store": {{.Jetstream.MaxMemoryStore}},
    "store_dir": {{ natsQuote .Jetstream.StoreDir }}
  },
  "accounts": {
    "terminus": {
      "jetstream": enabled,
      "users": [
        {{- range $index, $user := .Accounts.Terminus.Users }}
        {{- if $index}},{{ end }}
        {
          "user": {{ natsQuote $user.Username }},
          "password": {{ if eq $user.Username "admin" }}$ADMIN_PASSWORD{{ else }}{{ $user.Password | quoteOrNot }}{{ end }},
          "permissions": {
            "publish": {
              "allow": [{{ range $i, $allow := $user.Permissions.Publish.Allow }}{{ if $i }}, {{ end }}{{ natsQuote $allow }}{{ end }}]
            },
            "subscribe": {
              "allow": [{{ range $i, $allow := $user.Permissions.Subscribe.Allow }}{{ if $i }}, {{ end }}{{ natsQuote $allow }}{{ end }}]
            }
          }
        }
        {{- end }}
      ]
    }
  },
  "port": {{ .Port }},
  "pid_file": {{ natsQuote .PidFile }},
  "server_name": {{ natsQuote .ServerName }}
}
`

// unquotedPassword matches a bcrypt hash or a variable reference, the only
// passwords written without quotes. Anything else could end the value early.
var unquotedPassword = regexp.MustCompile(`^\$[A-Za-z0-9$./_]+$`)

func quoteOrNot(s string) string {
	if unquotedPassword.MatchString(s) {
		return s
	}
	return natsQuote(s)
}

// natsQuote renders s as a double-quoted NATS config string. Inside double
// quotes only backslash and the quote are special; the escapes the parser
// accepts are \t \n \r \" \\ and \xXX.
func natsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, `\x%02x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func renderConfigFile(config *Config) ([]byte, error) {
	funcMap := template.FuncMap{
		"quoteOrNot": quoteOrNot,
		"natsQuote":  natsQuote,
	}
	// klog.Infof("renderConfigFile: %##v\n", config)
	var buf bytes.Buffer
	tpl := template.Must(template.New("config").Funcs(funcMap).Parse(tmpl))
	err := tpl.Execute(&buf, config)
	if err != nil {
		return buf.Bytes(), err
	}
	return buf.Bytes(), nil
}

func Parse(data string) (*Config, error) {
	m, err := load.Parse(data)
	if err != nil {
		return nil, err
	}
	return decodeConfig(m)
}

func ParseFile(fp string) (*Config, error) {
	m, err := load.ParseFile(fp)
	if err != nil {
		return nil, err
	}
	return decodeConfig(m)
}

func decodeConfig(m map[string]interface{}) (*Config, error) {
	var config Config
	err := mapstructure.Decode(m, &config)
	if err != nil {
		klog.Infof("mapstructure decode: err=%v", err)
		return nil, err
	}
	return &config, nil
}
