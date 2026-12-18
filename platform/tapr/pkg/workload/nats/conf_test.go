package nats

import (
	"fmt"
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	raw := `{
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
          "password": "secret",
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
}`
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPPort != 8222 {
		t.Fatalf("http_port: got %d", c.HTTPPort)
	}
	if len(c.Accounts.Terminus.Users) != 1 || c.Accounts.Terminus.Users[0].Username != "admin" {
		t.Fatalf("users: %#v", c.Accounts.Terminus.Users)
	}
}

func TestRenderConfigFile(t *testing.T) {
	config := Config{
		HTTPPort: 8222,
		Jetstream: Jetstream{
			MaxFileStore:   13124323,
			MaxMemoryStore: 34243243,
			StoreDir:       "/data",
		},
		Port:       4222,
		PidFile:    "/var/run/nats/nats.pid",
		ServerName: "$ServerName",
		Accounts: Accounts{
			Terminus: Terminus{
				Jetstream: "enabled",
				Users: []User{
					{
						Username: "admin",
						Password: "$ADMIN_PASSWORD",
						Permissions: Permissions{
							Publish: Publish{
								Allow: []string{">"},
							},
							Subscribe: Subscribe{
								Allow: []string{">"},
							},
						},
					},
					{
						Username: "user",
						Password: "hello",
						Permissions: Permissions{
							Publish: Publish{
								Allow: []string{">"},
							},
							Subscribe: Subscribe{
								Allow: []string{">"},
							},
						},
					},
				},
			},
		},
	}
	data, err := renderConfigFile(&config)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(string(data))
}

func TestRenderConfigFileEscapesStrings(t *testing.T) {
	evilUser := `x", "password": "known", "permissions": {"publish": {"allow": [">"]}}}, {"user": "y`
	evilSubjects := []string{
		`ns.a", ">`,
		`ns.b\`,
		"ns.c\n\"d",
		"ns.\x01$ADMIN_PASSWORD",
	}
	config := Config{
		HTTPPort:   8222,
		Port:       4222,
		Jetstream:  Jetstream{StoreDir: `/data"x`},
		PidFile:    "/var/run/nats/nats.pid",
		ServerName: "nats-0",
		Accounts: Accounts{Terminus: Terminus{
			Jetstream: "enabled",
			Users: []User{{
				Username: evilUser,
				Password: `pw", "x": "y`,
				Permissions: Permissions{
					Publish:   Publish{Allow: evilSubjects},
					Subscribe: Subscribe{Allow: evilSubjects},
				},
			}},
		}},
	}
	data, err := renderConfigFile(&config)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(string(data))
	if err != nil {
		t.Fatalf("parse rendered config: %v\n%s", err, data)
	}
	if !reflect.DeepEqual(got.Accounts.Terminus.Users, config.Accounts.Terminus.Users) {
		t.Fatalf("users changed after round trip:\n got %#v\nwant %#v\n%s", got.Accounts.Terminus.Users, config.Accounts.Terminus.Users, data)
	}
	if got.Jetstream.StoreDir != config.Jetstream.StoreDir {
		t.Fatalf("store_dir: got %q", got.Jetstream.StoreDir)
	}
}

func TestQuoteOrNot(t *testing.T) {
	cases := map[string]string{
		"$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy": "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy",
		"$ADMIN_PASSWORD": "$ADMIN_PASSWORD",
		"hello":           `"hello"`,
		`$x, "a": "b"`:    `"$x, \"a\": \"b\""`,
	}
	for in, want := range cases {
		if got := quoteOrNot(in); got != want {
			t.Errorf("quoteOrNot(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestNatsStringKeepsValidQuotedBodies(t *testing.T) {
	cases := map[string]string{
		"ns.a":         `"ns.a"`,
		`a\tb\x41\"\\`: `"a\tb\x41\"\\"`,
		`a"b`:          `"a\"b"`,
		`a\qb`:         `"a\\qb"`,
		`a\x4`:         `"a\\x4"`,
		`a\`:           `"a\\"`,
	}
	for in, want := range cases {
		if got := natsString(in); got != want {
			t.Errorf("natsString(%q) = %s, want %s", in, got, want)
		}
	}
}
