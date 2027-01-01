package main

import "testing"

func TestValidatePsiphonClientConfigRequiresOfficialIdentityAndServerSource(t *testing.T) {
	valid := []byte(`{"SponsorId":"sponsor","PropagationChannelId":"channel","RemoteServerListURLs":["https://example.invalid/list"]}`)
	if err := validatePsiphonClientConfig(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	cases := []struct {
		name string
		raw  string
	}{
		{"missing sponsor", `{"PropagationChannelId":"channel","TargetServerEntry":"entry"}`},
		{"missing propagation channel", `{"SponsorId":"sponsor","TargetServerEntry":"entry"}`},
		{"missing server source", `{"SponsorId":"sponsor","PropagationChannelId":"channel"}`},
		{"invalid json", `{not-json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePsiphonClientConfig([]byte(tc.raw)); err == nil {
				t.Fatal("expected config validation error")
			}
		})
	}
}
