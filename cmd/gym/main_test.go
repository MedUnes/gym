package main

import (
	"reflect"
	"testing"
)

func TestOptionalResume(t *testing.T) {
	cases := map[string][2][]string{
		"alone":        {{"--resume"}, {"--resume", "latest"}},
		"before flag":  {{"--resume", "--agent", "manual"}, {"--resume", "latest", "--agent", "manual"}},
		"with dir":     {{"--resume", "/x/scan"}, {"--resume", "/x/scan"}},
		"with equals":  {{"--resume=/x/scan"}, {"--resume=/x/scan"}},
		"not resuming": {{"--agent", "claude"}, {"--agent", "claude"}},
	}
	for name, c := range cases {
		if got := optionalValue(c[0], "resume", "latest"); !reflect.DeepEqual(got, c[1]) {
			t.Fatalf("%s: %v → %v, want %v", name, c[0], got, c[1])
		}
	}
}
