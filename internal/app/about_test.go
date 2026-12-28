package app_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

//nolint:paralleltest // The version and the address are shared.
func Test_CheckUpdate(t *testing.T) {
	a := app.New(profiles.Store{Dir: t.TempDir()})
	for name, tt := range map[string]struct {
		version, body, want, err string
		status                   int
	}{
		"newer":               {version: "0.4.0", body: `{"tag_name":"v0.4.1"}`, want: "0.4.1"},
		"compares as numbers": {version: "0.9.0", body: `{"tag_name":"v0.10.0"}`, want: "0.10.0"},
		"same":                {version: "0.4.0", body: `{"tag_name":"v0.4.0"}`},
		"older":               {version: "1.0.0", body: `{"tag_name":"v0.4.9"}`},
		"development":         {version: "0.0.0", body: `{"tag_name":"v0.4.0"}`, want: "0.4.0"},
		"unknown tag":         {version: "0.4.0", body: `{"tag_name":"v0.5.0-rc1"}`, err: `unknown version "v0.5.0-rc1"`},
		"no tag":              {version: "0.4.0", body: `{}`, err: `unknown version ""`},
		"not JSON":            {version: "0.4.0", body: `<html>`, err: "cannot check for updates"},
		"refused":             {version: "0.4.0", status: http.StatusForbidden, err: "GitHub answered 403"},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			app.SetReleaseForTest(t, tt.version, server.URL)
			got, err := a.CheckUpdate(t.Context())
			if tt.err != "" {
				require.ErrorContains(t, err, tt.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

//nolint:paralleltest // The version is shared.
func Test_Version(t *testing.T) {
	a := app.New(profiles.Store{Dir: t.TempDir()})
	require.Empty(t, a.Version())
	app.SetReleaseForTest(t, "0.4.0", "")
	require.Equal(t, "0.4.0", a.Version())
}
