/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

// An install that still sets a webhook flag must start, with a warning, rather
// than exit on "unknown flag".
func TestDeprecatedWebhookFlags_WarnAndAreIgnored(t *testing.T) {
	for _, name := range deprecatedWebhookFlags {
		t.Run(name, func(t *testing.T) {
			cmd := NewRootCommand()
			// Cobra prints flag warnings to the out writer, or stderr when unset.
			var out bytes.Buffer
			cmd.SetOut(&out)
			// A directory that does not exist: the old option failed startup here.
			if err := cmd.ParseFlags([]string{"--" + name, "/does/not/exist"}); err != nil {
				t.Fatalf("ParseFlags: %v", err)
			}
			if got := out.String(); !strings.Contains(got, "--"+name) || !strings.Contains(got, deprecatedWebhookFlagMessage) {
				t.Errorf("warning: got %q, want it to name --%s and say it is ignored", got, name)
			}
			if strings.Contains(cmd.UsageString(), name) {
				t.Errorf("--%s is still advertised in the usage text", name)
			}
			assertLoadsDefaults(t, func() (Options, error) {
				return Load(cmd.Flags(), zap.Options{}, "", false)
			})
		})
	}
}

func TestLoad_RemovedWebhookConfigAndEnvAreIgnored(t *testing.T) {
	t.Setenv("FATHOM_WEBHOOK_CERT_PATH", "/does/not/exist")
	t.Setenv("FATHOM_WEBHOOK_CERT_NAME", "")
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("webhook:\n  cert_path: /does/not/exist\n  cert_key: \"\"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	fs, zapOpts := newTestFlags(t)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertLoadsDefaults(t, func() (Options, error) {
		return Load(fs, *zapOpts, configPath, true)
	})
}

// assertLoadsDefaults checks that load yields the built-in defaults and that
// they validate.
func assertLoadsDefaults(t *testing.T, load func() (Options, error)) {
	t.Helper()
	got, err := load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	want := DefaultOptions()
	got.Zap = want.Zap
	got.Metrics.ProjectedLabels = nil // nil and empty mean the same
	if !reflect.DeepEqual(got, want) {
		t.Errorf("options: got %+v, want defaults %+v", got, want)
	}
}
