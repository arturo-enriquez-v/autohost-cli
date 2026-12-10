// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (c) 2026 Arturo (AutoHost)

package enrollapi

import "testing"

func TestErrorMessage(t *testing.T) {
	cases := map[string]string{
		`{"error":"enroll token expired"}`: "enroll token expired",
		"enroll token expired\n":           "enroll token expired",
		`{"other":1}`:                      `{"other":1}`,
		"":                                 "",
	}
	for body, want := range cases {
		if got := errorMessage([]byte(body)); got != want {
			t.Errorf("errorMessage(%q) = %q, want %q", body, got, want)
		}
	}
}
