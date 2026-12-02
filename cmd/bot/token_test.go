package main

import "testing"

func TestConfiguredToken(t *testing.T) {
	original := embeddedToken
	t.Cleanup(func() { embeddedToken = original })
	for _, tc := range []struct {
		name, embedded, environment, want string
	}{
		{"unconfigured", "", "", ""},
		{"environment only", "", "environment-test", "environment-test"},
		{"embedded only", "embedded-test", "", "embedded-test"},
		{"environment overrides embedded", "embedded-test", "environment-test", "environment-test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			embeddedToken = tc.embedded
			t.Setenv("TELEGRAM_BOT_TOKEN", tc.environment)
			if configuredToken() != tc.want {
				t.Fatal("wrong token source selected")
			}
		})
	}
}
