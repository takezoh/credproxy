package config

import "testing"

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		c       Config
		wantErr bool
	}{
		{
			name: "valid minimal",
			c: Config{
				ListenTCP: "127.0.0.1:9787",
				Routes:    []Route{{Path: "/x", Upstream: "https://example.com"}},
			},
		},
		{
			name: "valid unix only",
			c: Config{
				ListenUnix: "/tmp/test.sock",
				Routes:     []Route{{Path: "/x", Upstream: "https://example.com"}},
			},
		},
		{
			name: "valid named pipe and peer SID",
			c: Config{
				ListenPipe:     `\\.\pipe\credproxyd-broker-S-1-5-21-1-2-3-1000`,
				RequirePeerSID: "S-1-5-21-1-2-3-1000",
			},
		},
		{
			name:    "peer SID without named pipe",
			c:       Config{ListenTCP: "127.0.0.1:9787", RequirePeerSID: "S-1-5-21-1-2-3-1000"},
			wantErr: true,
		},
		{
			name: "valid credential_command only (no upstream)",
			c: Config{
				ListenTCP: "127.0.0.1:9787",
				Routes:    []Route{{Path: "/x", CredentialCommand: []string{"hook.sh"}}},
			},
		},
		{
			name:    "no listeners",
			c:       Config{Routes: []Route{{Path: "/x", Upstream: "https://example.com"}}},
			wantErr: true,
		},
		{
			name: "missing route path",
			c: Config{
				ListenTCP: "127.0.0.1:9787",
				Routes:    []Route{{Upstream: "https://example.com"}},
			},
			wantErr: true,
		},
		{
			name: "route missing upstream and credential_command",
			c: Config{
				ListenTCP: "127.0.0.1:9787",
				Routes:    []Route{{Path: "/x"}},
			},
			wantErr: true,
		},
		{
			name: "no routes is valid",
			c:    Config{ListenTCP: "127.0.0.1:9787"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The daemon-wide budget is required at load time; these cases are
			// about the other fields, so give them a valid one.
			c := tt.c
			if c.ResolveTimeoutSec == 0 {
				c.ResolveTimeoutSec = 5
			}
			if c.MaxConcurrentResolutions == 0 {
				c.MaxConcurrentResolutions = 4
			}
			err := validate(c)
			if (err != nil) != tt.wantErr {
				t.Errorf("validate() err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
