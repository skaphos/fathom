/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package app

import "github.com/spf13/pflag"

// deprecatedWebhookFlags are options Fathom once registered for a webhook
// server it never ran. An unknown flag stops the operator at startup, so they
// still parse, and are ignored, to keep an upgrade from crash-looping an
// install that sets them. Delete this file, its
// test and its caller for 1.0.0 (#448).
var deprecatedWebhookFlags = []string{"webhook-cert-path", "webhook-cert-name", "webhook-cert-key"}

const deprecatedWebhookFlagMessage = "it is ignored because Fathom serves no webhook; remove it before upgrading to 1.0.0, which rejects it"

// registerDeprecatedFlags registers flags that parse but do nothing. They are
// hidden from --help, and pflag prints a warning to stderr when one is set.
// They have no Viper key, so nothing can read their values.
func registerDeprecatedFlags(fs *pflag.FlagSet) {
	for _, name := range deprecatedWebhookFlags {
		fs.String(name, "", "Ignored.")
		f := fs.Lookup(name)
		f.Deprecated = deprecatedWebhookFlagMessage
		f.Hidden = true
	}
}
